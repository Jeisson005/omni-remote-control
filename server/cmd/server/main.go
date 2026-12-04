package main

import (
	"context"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/Jeisson005/omni-remote-control/server/internal/api"
	"github.com/Jeisson005/omni-remote-control/server/internal/auth"
	"github.com/Jeisson005/omni-remote-control/server/internal/db"
	"github.com/Jeisson005/omni-remote-control/server/internal/push"
	"github.com/Jeisson005/omni-remote-control/server/internal/ws"
)

func main() {
	port := os.Getenv("PORT")
	if port == "" {
		port = "8090"
	}

	dbURL := os.Getenv("DATABASE_URL")
	if dbURL == "" {
		log.Fatal("DATABASE_URL is required")
	}
	adminKey := os.Getenv("OMNI_ADMIN_KEY")
	if len(adminKey) < 32 {
		log.Fatal("OMNI_ADMIN_KEY is required (at least 32 characters): it protects the API and MCP")
	}

	log.Printf("Starting Omni Remote Control Server on port :%s", port)

	database, err := db.Connect(dbURL)
	if err != nil {
		log.Fatalf("Database initialization error: %v", err)
	}
	database.RunRetention(db.RetentionFromEnv())

	pushClient := push.NewFromEnv()
	panelKey := os.Getenv("OMNI_PANEL_KEY")
	if panelKey != "" && len(panelKey) < 32 {
		log.Fatal("OMNI_PANEL_KEY must be at least 32 characters")
	}
	authn := auth.New(adminKey, panelKey, database)
	hub := ws.NewHub(database, pushClient, authn)
	serverAPI := api.NewServer(database, hub, authn)
	router := serverAPI.SetupRoutes()

	// No Read/WriteTimeout: shell commands and MCP responses may run for
	// minutes (up to the 600 s shell limit); headers still have a deadline.
	httpServer := &http.Server{
		Addr:              ":" + port,
		Handler:           router,
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       120 * time.Second,
	}

	// Server run in goroutine
	go func() {
		log.Printf("Omni Server %s listening on :%s (MCP at /mcp)", api.Version, port)
		if err := httpServer.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Fatalf("HTTP server error: %v", err)
		}
	}()

	// Graceful shutdown
	quit := make(chan os.Signal, 1)
	signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)
	<-quit

	log.Println("Shutting down server...")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	if err := httpServer.Shutdown(ctx); err != nil {
		log.Fatalf("Server forced to shutdown: %v", err)
	}

	log.Println("Server exiting gracefully")
}
