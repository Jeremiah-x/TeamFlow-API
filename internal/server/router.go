package server

import (
	"context"
	"log"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
	"github.com/jackc/pgx/v5/pgxpool"
)

type Pinger interface {
	Ping(ctx context.Context) error
}

type Server struct {
	DB Pinger
}

func NewRouter(pool *pgxpool.Pool) http.Handler {
	s := &Server{
		DB: pool,
	}

	r := chi.NewRouter()
	r.Use(middleware.Logger)
	r.Use(middleware.Recoverer)

	r.Get("/health", s.healthHandler)
	r.Get("/hello", s.helloHandler)
	r.Get("/slow", s.slowHandler)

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
			log.Printf("failed to write head response: %v", writeErr)
		}
		return
	}

	w.WriteHeader(http.StatusOK)

	_, err := w.Write([]byte(`{"status":"ok","database":"connected"}`))
	if err != nil {

		log.Printf("failed to write head response: %v", err)
	}
}
