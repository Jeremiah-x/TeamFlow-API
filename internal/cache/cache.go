package cache

import (
	"context"
	"errors"
	"fmt"
	"time"
)

// ErrCacheMiss indicates that the requested key does not exist in cache.
var ErrCacheMiss = errors.New("cache miss")

// Cache defines the application-level cache-aside operations without leaking Redis specifics.
type Cache interface {
	Get(ctx context.Context, key string, dest any) error
	Set(ctx context.Context, key string, value any, ttl time.Duration) error
	Delete(ctx context.Context, keys ...string) error
}

// OrgDetailsKey returns the tenant-scoped cache key for organization details.
func OrgDetailsKey(organizationID string) string {
	return fmt.Sprintf("org:%s:details", organizationID)
}

// ProjectDetailsKey returns the tenant-scoped cache key for project details.
func ProjectDetailsKey(organizationID, projectID string) string {
	return fmt.Sprintf("org:%s:project:%s", organizationID, projectID)
}

// MemberRoleKey returns the tenant-scoped cache key for an organization member's role.
func MemberRoleKey(organizationID, userID string) string {
	return fmt.Sprintf("org:%s:member:%s:role", organizationID, userID)
}
