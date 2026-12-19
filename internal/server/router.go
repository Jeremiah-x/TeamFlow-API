package server

import (
	"context"
	"log"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
	"github.com/jeremiah-x2/teamflow-api/internal/handler"
	customMiddleware "github.com/jeremiah-x2/teamflow-api/internal/middleware"
)

type Pinger interface {
	Ping(ctx context.Context) error
}

type Server struct {
	DB Pinger
}

func NewRouter(
	db Pinger,
	authHandler *handler.AuthHandler,
	projectHandler *handler.ProjectHandler,
	taskHandler *handler.TaskHandler,
	orgService customMiddleware.OrganizationAuthorizer,
	jwtSecret string,
) http.Handler {
	s := &Server{
		DB: db,
	}

	r := chi.NewRouter()
	r.Use(middleware.Logger)
	r.Use(middleware.Recoverer)

	r.Get("/health", s.healthHandler)
	r.Get("/hello", s.helloHandler)
	r.Get("/slow", s.slowHandler)

	r.Post("/auth/register", authHandler.Register)

	r.Group(func(r chi.Router) {
		r.Use(customMiddleware.AuthMiddleware(jwtSecret))

		r.Get("/profile", authHandler.Profile)

		r.Route("/organizations/{organization_id}", func(r chi.Router) {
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
				Patch("/projects/{project_id}/tasks/{task_id}", taskHandler.UpdateTask)

			r.With(customMiddleware.OrganizationAuthMiddleware(orgService, "delete")).
				Delete("/projects/{project_id}/tasks/{task_id}", taskHandler.DeleteTask)

			r.With(customMiddleware.OrganizationAuthMiddleware(orgService, "update")).
				Patch("/projects/{project_id}/tasks/{task_id}/status", taskHandler.UpdateTaskStatus)

			r.With(customMiddleware.OrganizationAuthMiddleware(orgService, "update")).
				Patch("/projects/{project_id}/tasks/{task_id}/assignee", taskHandler.UpdateTaskAssignee)

			r.With(customMiddleware.OrganizationAuthMiddleware(orgService, "update")).
				Patch("/projects/{project_id}/tasks/{task_id}/priority", taskHandler.UpdateTaskPriority)
		})
	})

	return r
}

func (s *Server) slowHandler(w http.ResponseWriter, r *http.Request) {
	log.Println("Slow request started")
	time.Sleep(8 * time.Second)
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)

	_, err := w.Write([]byte(`{"status":"ok","message":"slow request completed"}`))

	if err != nil {
		log.Printf("failed to write slow request: %v", err)
	}
}

func (s *Server) helloHandler(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)

	_, err := w.Write([]byte(`{"status":"ok","message":"Welcome to the TeamFlow API"}`))
	if err != nil {
		log.Printf("failed to write hello response: %v", err)
	}
}

func (s *Server) healthHandler(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	if err := s.DB.Ping(r.Context()); err != nil {
		w.WriteHeader(http.StatusServiceUnavailable)
		_, writeErr := w.Write([]byte(`{"status":"error","database":"disconnected"}`))
		if writeErr != nil {
			log.Printf("failed to write health response: %v", writeErr)
		}
		return
	}

	w.WriteHeader(http.StatusOK)

	_, err := w.Write([]byte(`{"status":"ok","database":"connected"}`))
	if err != nil {

		log.Printf("failed to write head response: %v", err)
	}
}
