package server

import (
	"context"
	"log/slog"
	"net"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
	"github.com/jeremiah-x2/teamflow-api/internal/handler"
	customMiddleware "github.com/jeremiah-x2/teamflow-api/internal/middleware"
	"github.com/jeremiah-x2/teamflow-api/internal/observability"
	"github.com/jeremiah-x2/teamflow-api/internal/ratelimit"
)

type Pinger interface {
	Ping(ctx context.Context) error
}

// RateLimitConfig configures distributed rate limiting policies applied by the HTTP router.
type RateLimitConfig struct {
	AuthPerMin       int
	UserPerMin       int
	InvitePerHour    int
	PassResetPerHour int
	TrustedProxies   []*net.IPNet
	Metrics          customMiddleware.RateLimitMetrics
}

type Server struct {
	DB                  Pinger
	Redis               Pinger
	Logger              *slog.Logger
	Metrics             *observability.Registry
	NotificationHandler *handler.NotificationHandler
	JobsHandler         *handler.JobsHandler
	InternalAdminToken  string
	RateLimiter         ratelimit.Limiter
	RateLimitConfig     RateLimitConfig
	CORSConfig          *customMiddleware.CORSConfig
	DebugRoutes         bool
}

// RouterOption configures optional dependencies on Server without changing NewRouter's core signature.
type RouterOption func(*Server)

// WithRedisHealth configures Redis health reporting on the /health endpoint.
func WithRedisHealth(redisPinger Pinger) RouterOption {
	return func(s *Server) {
		s.Redis = redisPinger
	}
}

// WithNotificationHandler mounts organization-scoped notification endpoints.
func WithNotificationHandler(h *handler.NotificationHandler) RouterOption {
	return func(s *Server) {
		s.NotificationHandler = h
	}
}

// WithJobsHandler mounts protected internal job inspection endpoints.
func WithJobsHandler(h *handler.JobsHandler, internalAdminToken string) RouterOption {
	return func(s *Server) {
		s.JobsHandler = h
		s.InternalAdminToken = internalAdminToken
	}
}

// WithRateLimiter enables Redis-backed distributed rate limiting across auth, user API, and invitation routes.
func WithRateLimiter(limiter ratelimit.Limiter, cfg RateLimitConfig) RouterOption {
	return func(s *Server) {
		s.RateLimiter = limiter
		s.RateLimitConfig = cfg
	}
}

// WithCORS enables cross-origin resource sharing using explicit allowed origins and credentials settings.
func WithCORS(allowedOrigins []string, allowCredentials bool) RouterOption {
	return func(s *Server) {
		s.CORSConfig = &customMiddleware.CORSConfig{
			AllowedOrigins:   allowedOrigins,
			AllowCredentials: allowCredentials,
		}
	}
}

// WithDebugRoutes controls whether development/diagnostic routes (/slow, /hello) are registered.
func WithDebugRoutes(enabled bool) RouterOption {
	return func(s *Server) {
		s.DebugRoutes = enabled
	}
}

// WithLogger configures the structured logger used by HTTP request logging and probe handlers.
func WithLogger(logger *slog.Logger) RouterOption {
	return func(s *Server) {
		s.Logger = logger
	}
}

// WithMetrics enables Prometheus metrics collection and exposes GET /internal/metrics behind InternalAdminMiddleware.
func WithMetrics(metrics *observability.Registry) RouterOption {
	return func(s *Server) {
		s.Metrics = metrics
	}
}

func NewRouter(
	db Pinger,
	authHandler *handler.AuthHandler,
	organizationHandler *handler.OrganizationHandler,
	invitationHandler *handler.InvitationHandler,
	projectHandler *handler.ProjectHandler,
	taskHandler *handler.TaskHandler,
	commentHandler *handler.CommentHandler,
	activityHandler *handler.ActivityHandler,
	orgService customMiddleware.OrganizationAuthorizer,
	jwtSecret string,
	opts ...RouterOption,
) http.Handler {
	s := &Server{
		DB:          db,
		DebugRoutes: true,
	}
	for _, opt := range opts {
		if opt != nil {
			opt(s)
		}
	}

	r := chi.NewRouter()
	r.Use(middleware.RequestID)
	r.Use(customMiddleware.RequestLogger(s.logger(), s.Metrics))
	r.Use(middleware.Recoverer)
	if s.CORSConfig != nil {
		r.Use(customMiddleware.CORS(*s.CORSConfig))
	}

	r.Get("/health", s.healthHandler)
	r.Get("/ready", s.readyHandler)
	if s.DebugRoutes {
		r.Get("/hello", s.helloHandler)
		r.Get("/slow", s.slowHandler)
	}

	r.Group(func(r chi.Router) {
		if s.RateLimiter != nil && s.RateLimitConfig.AuthPerMin > 0 {
			r.Use(customMiddleware.RateLimit(s.RateLimiter, customMiddleware.RateLimitPolicy{
				Scope:       "auth_ip",
				Limit:       s.RateLimitConfig.AuthPerMin,
				Window:      time.Minute,
				FailureMode: customMiddleware.FailClosed,
				Metrics:     s.rateLimitMetrics(),
				KeyFunc: func(r *http.Request) string {
					return ratelimit.AuthKey(customMiddleware.ClientIP(r, s.RateLimitConfig.TrustedProxies))
				},
			}))
		}
		r.Post("/auth/register", authHandler.Register)
		r.Post("/auth/login", authHandler.Login)
		r.Post("/auth/refresh", authHandler.Refresh)
		r.Post("/auth/logout", authHandler.Logout)
		r.Post("/auth/reset-password", authHandler.ResetPassword)
	})

	r.Group(func(r chi.Router) {
		if s.RateLimiter != nil && s.RateLimitConfig.PassResetPerHour > 0 {
			r.Use(customMiddleware.RateLimit(s.RateLimiter, customMiddleware.RateLimitPolicy{
				Scope:       "password_reset_ip",
				Limit:       s.RateLimitConfig.PassResetPerHour,
				Window:      time.Hour,
				FailureMode: customMiddleware.FailClosed,
				Metrics:     s.rateLimitMetrics(),
				KeyFunc: func(r *http.Request) string {
					return ratelimit.PasswordResetKey(customMiddleware.ClientIP(r, s.RateLimitConfig.TrustedProxies))
				},
			}))
		}
		r.Post("/auth/forgot-password", authHandler.ForgotPassword)
	})
	r.Get("/invitations/{token}", invitationHandler.GetInvitationByToken)

	r.Group(func(r chi.Router) {
		r.Use(customMiddleware.AuthMiddleware(jwtSecret))
		if s.RateLimiter != nil && s.RateLimitConfig.UserPerMin > 0 {
			r.Use(customMiddleware.RateLimit(s.RateLimiter, customMiddleware.RateLimitPolicy{
				Scope:       "user_api",
				Limit:       s.RateLimitConfig.UserPerMin,
				Window:      time.Minute,
				FailureMode: customMiddleware.FailOpen,
				Metrics:     s.rateLimitMetrics(),
				KeyFunc: func(r *http.Request) string {
					userID, ok := customMiddleware.GetUserID(r.Context())
					if !ok || userID == "" {
						return ""
					}
					return ratelimit.UserKey(userID)
				},
			}))
		}

		r.Get("/profile", authHandler.Profile)
		r.Put("/profile", authHandler.UpdateProfile)
		r.Put("/profile/password", authHandler.ChangePassword)

		r.Post("/organizations", organizationHandler.CreateOrganization)
		r.Get("/organizations", organizationHandler.ListOrganizations)
		r.Post("/invitations/accept", invitationHandler.AcceptInvitation)
		r.Post("/invitations/{token}/accept", invitationHandler.AcceptInvitationByToken)

		r.Route("/organizations/{organization_id}", func(r chi.Router) {
			r.With(customMiddleware.OrganizationAuthMiddleware(orgService, "read")).
				Get("/", organizationHandler.GetOrganizationByID)
			r.With(customMiddleware.OrganizationAuthMiddleware(orgService, "update")).
				Put("/", organizationHandler.UpdateOrganization)
			r.With(customMiddleware.OrganizationAuthMiddleware(orgService, "delete")).
				Delete("/", organizationHandler.DeleteOrganization)
			r.With(customMiddleware.OrganizationAuthMiddleware(orgService, "read")).
				Get("/dashboard/metrics", organizationHandler.GetDashboardMetrics)
			r.With(customMiddleware.OrganizationAuthMiddleware(orgService, "read")).
				Get("/tasks", taskHandler.ListOrganizationTasks)

			r.With(customMiddleware.OrganizationAuthMiddleware(orgService, "read")).
				Get("/members", organizationHandler.ListMembers)
			r.With(customMiddleware.OrganizationAuthMiddleware(orgService, "read")).
				Delete("/members/me", organizationHandler.LeaveOrganization)
			r.With(customMiddleware.OrganizationAuthMiddleware(orgService, "read")).
				Get("/members/{user_id}", organizationHandler.GetMember)
			r.With(customMiddleware.OrganizationAuthMiddleware(orgService, "update")).
				Put("/members/{user_id}/role", organizationHandler.UpdateMemberRole)
			r.With(customMiddleware.OrganizationAuthMiddleware(orgService, "delete")).
				Delete("/members/{user_id}", organizationHandler.RemoveMember)

			inviteMiddleware := []func(http.Handler) http.Handler{
				customMiddleware.OrganizationAuthMiddleware(orgService, "create"),
			}
			if s.RateLimiter != nil && s.RateLimitConfig.InvitePerHour > 0 {
				inviteMiddleware = append(inviteMiddleware, customMiddleware.RateLimit(s.RateLimiter, customMiddleware.RateLimitPolicy{
					Scope:       "invitation_create",
					Limit:       s.RateLimitConfig.InvitePerHour,
					Window:      time.Hour,
					FailureMode: customMiddleware.FailClosed,
					Metrics:     s.rateLimitMetrics(),
					KeyFunc: func(r *http.Request) string {
						userID, ok := customMiddleware.GetUserID(r.Context())
						if !ok || userID == "" {
							return ""
						}
						return ratelimit.InvitationKey(userID)
					},
				}))
			}
			r.With(inviteMiddleware...).
				Post("/invitations", invitationHandler.InviteMember)
			r.With(customMiddleware.OrganizationAuthMiddleware(orgService, "read")).
				Get("/invitations", invitationHandler.ListInvitations)
			r.With(customMiddleware.OrganizationAuthMiddleware(orgService, "delete")).
				Delete("/invitations/{invitation_id}", invitationHandler.RevokeInvitation)

			r.With(customMiddleware.OrganizationAuthMiddleware(orgService, "create")).Post("/projects", projectHandler.CreateProject)
			r.With(customMiddleware.OrganizationAuthMiddleware(orgService, "read")).Get("/projects", projectHandler.ListProjects)
			r.With(customMiddleware.OrganizationAuthMiddleware(orgService, "read")).Get("/projects/{project_id}", projectHandler.GetProjectByID)

			r.With(customMiddleware.OrganizationAuthMiddleware(orgService, "update")).
				Put("/projects/{project_id}", projectHandler.UpdateProject)

			r.With(customMiddleware.OrganizationAuthMiddleware(orgService, "delete")).
				Delete("/projects/{project_id}", projectHandler.DeleteProject)

			r.With(customMiddleware.OrganizationAuthMiddleware(orgService, "create")).
				Post("/projects/{project_id}/tasks", taskHandler.CreateTask)

			r.With(customMiddleware.OrganizationAuthMiddleware(orgService, "read")).
				Get("/projects/{project_id}/tasks", taskHandler.ListTasks)

			r.With(customMiddleware.OrganizationAuthMiddleware(orgService, "read")).
				Get("/projects/{project_id}/tasks/{task_id}", taskHandler.GetTaskByID)

			r.With(customMiddleware.OrganizationAuthMiddleware(orgService, "update")).
				Put("/projects/{project_id}/tasks/{task_id}", taskHandler.UpdateTask)

			r.With(customMiddleware.OrganizationAuthMiddleware(orgService, "delete")).
				Delete("/projects/{project_id}/tasks/{task_id}", taskHandler.DeleteTask)

			r.With(customMiddleware.OrganizationAuthMiddleware(orgService, "update")).
				Patch("/projects/{project_id}/tasks/{task_id}/status", taskHandler.UpdateTaskStatus)

			r.With(customMiddleware.OrganizationAuthMiddleware(orgService, "update")).
				Patch("/projects/{project_id}/tasks/{task_id}/assignee", taskHandler.UpdateTaskAssignee)

			r.With(customMiddleware.OrganizationAuthMiddleware(orgService, "update")).
				Patch("/projects/{project_id}/tasks/{task_id}/priority", taskHandler.UpdateTaskPriority)

			r.With(customMiddleware.OrganizationAuthMiddleware(orgService, "create")).
				Post("/projects/{project_id}/tasks/{task_id}/comments", commentHandler.CreateComment)
			r.With(customMiddleware.OrganizationAuthMiddleware(orgService, "read")).
				Get("/projects/{project_id}/tasks/{task_id}/comments", commentHandler.ListComments)
			r.With(customMiddleware.OrganizationAuthMiddleware(orgService, "update")).
				Put("/projects/{project_id}/tasks/{task_id}/comments/{comment_id}", commentHandler.UpdateComment)
			r.With(customMiddleware.OrganizationAuthMiddleware(orgService, "update")).
				Delete("/projects/{project_id}/tasks/{task_id}/comments/{comment_id}", commentHandler.DeleteComment)

			r.With(customMiddleware.OrganizationAuthMiddleware(orgService, "read")).
				Get("/activities", activityHandler.ListOrganizationActivities)
			r.With(customMiddleware.OrganizationAuthMiddleware(orgService, "read")).
				Get("/projects/{project_id}/activities", activityHandler.ListProjectActivities)
			r.With(customMiddleware.OrganizationAuthMiddleware(orgService, "read")).
				Get("/projects/{project_id}/tasks/{task_id}/activities", activityHandler.ListTaskActivities)

			if s.NotificationHandler != nil {
				r.With(customMiddleware.OrganizationAuthMiddleware(orgService, "read")).
					Get("/notifications", s.NotificationHandler.ListNotifications)
				r.With(customMiddleware.OrganizationAuthMiddleware(orgService, "read")).
					Patch("/notifications/{notification_id}/read", s.NotificationHandler.MarkNotificationRead)
			}
		})
	})

	if s.JobsHandler != nil || s.Metrics != nil {
		r.Route("/internal", func(r chi.Router) {
			r.Use(customMiddleware.InternalAdminMiddleware(s.InternalAdminToken))
			if s.Metrics != nil {
				r.Handle("/metrics", s.Metrics.Handler())
			}
			if s.JobsHandler != nil {
				r.Route("/jobs", func(r chi.Router) {
					r.Get("/queues", s.JobsHandler.ListQueues)
					r.Get("/failed", s.JobsHandler.ListFailedJobs)
					r.Post("/failed/{queue}/{task_id}/retry", s.JobsHandler.RetryFailedJob)
				})
			}
		})
	}

	return r
}

func (s *Server) logger() *slog.Logger {
	if s.Logger != nil {
		return s.Logger
	}
	return slog.Default()
}

func (s *Server) rateLimitMetrics() customMiddleware.RateLimitMetrics {
	if s.RateLimitConfig.Metrics != nil {
		return s.RateLimitConfig.Metrics
	}
	if s.Metrics != nil {
		return s.Metrics
	}
	return nil
}

func (s *Server) slowHandler(w http.ResponseWriter, r *http.Request) {
	s.logger().Info("slow request started", "path", r.URL.Path)
	time.Sleep(8 * time.Second)
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)

	_, err := w.Write([]byte(`{"status":"ok","message":"slow request completed"}`))

	if err != nil {
		s.logger().Error("failed to write slow response", "error", err)
	}
}

func (s *Server) helloHandler(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)

	_, err := w.Write([]byte(`{"status":"ok","message":"Welcome to the TeamFlow API"}`))
	if err != nil {
		s.logger().Error("failed to write hello response", "error", err)
	}
}

const probePingTimeout = 2 * time.Second

func (s *Server) healthHandler(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")

	pingCtx, cancel := context.WithTimeout(r.Context(), probePingTimeout)
	defer cancel()

	if err := s.DB.Ping(pingCtx); err != nil {
		w.WriteHeader(http.StatusServiceUnavailable)
		if _, writeErr := w.Write([]byte(`{"status":"error","database":"disconnected"}`)); writeErr != nil {
			s.logger().Error("failed to write health response", "error", writeErr)
		}
		return
	}

	body := `{"status":"ok","database":"connected"}`
	if s.Redis != nil {
		if err := s.Redis.Ping(pingCtx); err != nil {
			body = `{"status":"ok","database":"connected","redis":"disconnected"}`
		} else {
			body = `{"status":"ok","database":"connected","redis":"connected"}`
		}
	}

	w.WriteHeader(http.StatusOK)

	if _, err := w.Write([]byte(body)); err != nil {
		s.logger().Error("failed to write health response", "error", err)
	}
}

func (s *Server) readyHandler(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")

	pingCtx, cancel := context.WithTimeout(r.Context(), probePingTimeout)
	defer cancel()

	if err := s.DB.Ping(pingCtx); err != nil {
		w.WriteHeader(http.StatusServiceUnavailable)
		if _, writeErr := w.Write([]byte(`{"status":"not_ready","database":"disconnected"}`)); writeErr != nil {
			s.logger().Error("failed to write ready response", "error", writeErr)
		}
		return
	}

	if s.Redis != nil {
		if err := s.Redis.Ping(pingCtx); err != nil {
			w.WriteHeader(http.StatusServiceUnavailable)
			if _, writeErr := w.Write([]byte(`{"status":"not_ready","database":"connected","redis":"disconnected"}`)); writeErr != nil {
				s.logger().Error("failed to write ready response", "error", writeErr)
			}
			return
		}
		w.WriteHeader(http.StatusOK)
		if _, writeErr := w.Write([]byte(`{"status":"ready","database":"connected","redis":"connected"}`)); writeErr != nil {
			s.logger().Error("failed to write ready response", "error", writeErr)
		}
		return
	}

	w.WriteHeader(http.StatusOK)
	if _, writeErr := w.Write([]byte(`{"status":"ready","database":"connected"}`)); writeErr != nil {
		s.logger().Error("failed to write ready response", "error", writeErr)
	}
}
