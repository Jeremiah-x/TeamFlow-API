package service_test

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jeremiah-x2/teamflow-api/internal/cache"
	"github.com/jeremiah-x2/teamflow-api/internal/repository"
	"github.com/jeremiah-x2/teamflow-api/internal/service"
)

type fakeCache struct {
	data        map[string][]byte
	getErr      error
	setErr      error
	delErr      error
	getCalls    int
	setCalls    int
	deleteCalls []string
	lastTTL     time.Duration
}

func newFakeCache() *fakeCache {
	return &fakeCache{
		data: make(map[string][]byte),
	}
}

func (f *fakeCache) Get(ctx context.Context, key string, dest any) error {
	f.getCalls++
	if f.getErr != nil {
		return f.getErr
	}
	raw, ok := f.data[key]
	if !ok {
		return cache.ErrCacheMiss
	}
	return json.Unmarshal(raw, dest)
}

func (f *fakeCache) Set(ctx context.Context, key string, value any, ttl time.Duration) error {
	f.setCalls++
	f.lastTTL = ttl
	if f.setErr != nil {
		return f.setErr
	}
	raw, err := json.Marshal(value)
	if err != nil {
		return err
	}
	f.data[key] = raw
	return nil
}

func (f *fakeCache) Delete(ctx context.Context, keys ...string) error {
	f.deleteCalls = append(f.deleteCalls, keys...)
	if f.delErr != nil {
		return f.delErr
	}
	for _, k := range keys {
		delete(f.data, k)
	}
	return nil
}

func TestOrganizationService_Caching(t *testing.T) {
	ctx := context.Background()
	orgID := "11111111-1111-1111-1111-111111111111"
	userID := "22222222-2222-2222-2222-222222222222"

	var orgUUID pgtype.UUID
	_ = orgUUID.Scan(orgID)
	var userUUID pgtype.UUID
	_ = userUUID.Scan(userID)

	t.Run("GetOrganizationByID hit and miss", func(t *testing.T) {
		repo := &FakeOrganizationRepository{
			Org: &repository.Organization{ID: orgUUID, Name: "Acme", Slug: "acme"},
		}
		c := newFakeCache()
		svc := service.NewOrganizationService(repo).WithCache(c, 5*time.Minute, time.Minute)

		// First call: cache miss -> DB hit -> populate cache.
		got1, err := svc.GetOrganizationByID(ctx, orgID)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if got1.Name != "Acme" || repo.GetOrgCalls != 1 || c.setCalls != 1 || c.lastTTL != 5*time.Minute {
			t.Fatalf("unexpected first lookup state: got=%+v calls=%d sets=%d ttl=%v", got1, repo.GetOrgCalls, c.setCalls, c.lastTTL)
		}

		// Second call: cache hit -> DB not queried again.
		got2, err := svc.GetOrganizationByID(ctx, orgID)
		if err != nil {
			t.Fatalf("unexpected second error: %v", err)
		}
		if got2.Name != "Acme" || repo.GetOrgCalls != 1 || c.getCalls != 2 {
			t.Fatalf("expected cache hit without DB query: got=%+v dbCalls=%d cacheGets=%d", got2, repo.GetOrgCalls, c.getCalls)
		}
	})

	t.Run("GetOrganizationByID fails open when cache fails", func(t *testing.T) {
		repo := &FakeOrganizationRepository{
			Org: &repository.Organization{ID: orgUUID, Name: "Acme", Slug: "acme"},
		}
		c := newFakeCache()
		c.getErr = errors.New("redis connection refused")
		c.setErr = errors.New("redis read-only")
		svc := service.NewOrganizationService(repo).WithCache(c, 5*time.Minute, time.Minute)

		got, err := svc.GetOrganizationByID(ctx, orgID)
		if err != nil {
			t.Fatalf("expected fail-open success, got %v", err)
		}
		if got.Name != "Acme" || repo.GetOrgCalls != 1 {
			t.Fatalf("expected fallback DB lookup, got=%+v calls=%d", got, repo.GetOrgCalls)
		}
	})

	t.Run("UpdateOrganization invalidates cache only after commit", func(t *testing.T) {
		repo := &FakeOrganizationRepository{
			Org: &repository.Organization{ID: orgUUID, Name: "Updated", Slug: "acme"},
		}
		c := newFakeCache()
		_ = c.Set(ctx, cache.OrgDetailsKey(orgID), repository.Organization{ID: orgUUID, Name: "Old", Slug: "acme"}, time.Minute)
		svc := service.NewOrganizationService(repo).WithCache(c, 5*time.Minute, time.Minute)

		// Failed DB update must NOT invalidate cache.
		repo.Err = repository.ErrOrganizationNotFound
		if _, err := svc.UpdateOrganization(ctx, orgID, "Updated", service.Optional[string]{}); err == nil {
			t.Fatal("expected error when update fails")
		}
		if len(c.deleteCalls) != 0 {
			t.Fatalf("expected no cache invalidation on failed update, got %v", c.deleteCalls)
		}

		// Successful DB update MUST invalidate org details key.
		repo.Err = nil
		if _, err := svc.UpdateOrganization(ctx, orgID, "Updated", service.Optional[string]{}); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(c.deleteCalls) != 1 || c.deleteCalls[0] != cache.OrgDetailsKey(orgID) {
			t.Fatalf("expected invalidation of %s, got %v", cache.OrgDetailsKey(orgID), c.deleteCalls)
		}
	})

	t.Run("DeleteOrganization invalidates cache after success", func(t *testing.T) {
		repo := &FakeOrganizationRepository{}
		c := newFakeCache()
		_ = c.Set(ctx, cache.OrgDetailsKey(orgID), repository.Organization{ID: orgUUID, Name: "Acme", Slug: "acme"}, time.Minute)
		svc := service.NewOrganizationService(repo).WithCache(c, 5*time.Minute, time.Minute)

		if err := svc.DeleteOrganization(ctx, orgID); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if _, ok := c.data[cache.OrgDetailsKey(orgID)]; ok {
			t.Fatal("expected org cache entry to be deleted")
		}
	})

	t.Run("AuthorizeAction caches role and membership mutations invalidate", func(t *testing.T) {
		repo := &FakeOrganizationRepository{
			Role:   "admin",
			Member: &repository.OrganizationMember{OrganizationID: orgUUID, UserID: userUUID, Role: "viewer"},
		}
		c := newFakeCache()
		svc := service.NewOrganizationService(repo).WithCache(c, 5*time.Minute, time.Minute)

		// First AuthorizeAction -> DB query + cache set.
		if err := svc.AuthorizeAction(ctx, userID, orgID, "read"); err != nil {
			t.Fatalf("unexpected auth error: %v", err)
		}
		// Second AuthorizeAction -> cached role hit.
		if err := svc.AuthorizeAction(ctx, userID, orgID, "delete"); err != nil {
			t.Fatalf("unexpected second auth error: %v", err)
		}
		if repo.GetMemberRoleCount != 1 {
			t.Fatalf("expected 1 DB GetMemberRole call due to cache hit, got %d", repo.GetMemberRoleCount)
		}

		// UpdateMemberRole invalidates target member role cache.
		targetID := "33333333-3333-3333-3333-333333333333"
		_ = c.Set(ctx, cache.MemberRoleKey(orgID, targetID), "member", time.Minute)
		if _, err := svc.UpdateMemberRole(ctx, userID, orgID, targetID, "viewer"); err != nil {
			t.Fatalf("unexpected update role error: %v", err)
		}
		if _, stillCached := c.data[cache.MemberRoleKey(orgID, targetID)]; stillCached {
			t.Fatal("expected target member role cache to be invalidated after UpdateMemberRole")
		}

		// RemoveMember invalidates target member role cache.
		_ = c.Set(ctx, cache.MemberRoleKey(orgID, targetID), "viewer", time.Minute)
		if err := svc.RemoveMember(ctx, orgID, targetID); err != nil {
			t.Fatalf("unexpected remove member error: %v", err)
		}
		if _, stillCached := c.data[cache.MemberRoleKey(orgID, targetID)]; stillCached {
			t.Fatal("expected target member role cache to be invalidated after RemoveMember")
		}

		// LeaveOrganization invalidates actor member role cache.
		if err := svc.LeaveOrganization(ctx, userID, orgID); err != nil {
			t.Fatalf("unexpected leave error: %v", err)
		}
		if _, stillCached := c.data[cache.MemberRoleKey(orgID, userID)]; stillCached {
			t.Fatal("expected actor member role cache to be invalidated after LeaveOrganization")
		}
	})
}

func TestProjectService_Caching(t *testing.T) {
	ctx := context.Background()
	orgID := "11111111-1111-1111-1111-111111111111"
	projID := "44444444-4444-4444-4444-444444444444"

	var orgUUID, projUUID pgtype.UUID
	_ = orgUUID.Scan(orgID)
	_ = projUUID.Scan(projID)

	t.Run("GetProjectByID hit miss and fail-open", func(t *testing.T) {
		repo := &FakeProjectRepository{
			Project: &repository.Project{ID: projUUID, OrganizationID: orgUUID, Name: "Core API"},
		}
		c := newFakeCache()
		svc := service.NewProjectService(repo).WithCache(c, 2*time.Minute)

		p1, err := svc.GetProjectByID(ctx, orgID, projID)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if p1.Name != "Core API" || repo.GetProjectByIDCount != 1 || c.lastTTL != 2*time.Minute {
			t.Fatalf("unexpected first lookup state: %+v calls=%d ttl=%v", p1, repo.GetProjectByIDCount, c.lastTTL)
		}

		p2, err := svc.GetProjectByID(ctx, orgID, projID)
		if err != nil {
			t.Fatalf("unexpected cached error: %v", err)
		}
		if p2.Name != "Core API" || repo.GetProjectByIDCount != 1 {
			t.Fatalf("expected cache hit without DB query, calls=%d", repo.GetProjectByIDCount)
		}

		c.getErr = errors.New("redis down")
		p3, err := svc.GetProjectByID(ctx, orgID, projID)
		if err != nil {
			t.Fatalf("expected fail-open lookup, got %v", err)
		}
		if p3.Name != "Core API" || repo.GetProjectByIDCount != 2 {
			t.Fatalf("expected fallback DB lookup, calls=%d", repo.GetProjectByIDCount)
		}
	})

	t.Run("UpdateProject and DeleteProject invalidate after commit", func(t *testing.T) {
		repo := &FakeProjectRepository{
			Project: &repository.Project{ID: projUUID, OrganizationID: orgUUID, Name: "Renamed"},
		}
		c := newFakeCache()
		key := cache.ProjectDetailsKey(orgID, projID)
		_ = c.Set(ctx, key, repository.Project{ID: projUUID, OrganizationID: orgUUID, Name: "Old"}, time.Minute)
		svc := service.NewProjectService(repo).WithCache(c, 2*time.Minute)

		repo.Err = repository.ErrProjectNotFound
		if _, err := svc.UpdateProject(ctx, orgID, projID, "Renamed", ""); err == nil {
			t.Fatal("expected error when UpdateProject fails")
		}
		if len(c.deleteCalls) != 0 {
			t.Fatalf("expected no invalidation on failed update, got %v", c.deleteCalls)
		}

		repo.Err = nil
		if _, err := svc.UpdateProject(ctx, orgID, projID, "Renamed", ""); err != nil {
			t.Fatalf("unexpected update error: %v", err)
		}
		if _, ok := c.data[key]; ok {
			t.Fatal("expected project cache entry deleted after UpdateProject")
		}

		_ = c.Set(ctx, key, repository.Project{ID: projUUID, OrganizationID: orgUUID, Name: "Renamed"}, time.Minute)
		if err := svc.DeleteProject(ctx, orgID, projID); err != nil {
			t.Fatalf("unexpected delete error: %v", err)
		}
		if _, ok := c.data[key]; ok {
			t.Fatal("expected project cache entry deleted after DeleteProject")
		}
	})
}
