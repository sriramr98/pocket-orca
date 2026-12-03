// Command controller runs the Lifecycle Controller HTTP server.
package main

import (
	"log"
	"net/http"
	"os"
	"time"

	"github.com/hosted-orca/controller/fly"
	"github.com/hosted-orca/controller/server"
)

func main() {
	port := os.Getenv("PORT")
	if port == "" {
		port = "8080"
	}

	provider := fly.NewProvider(fly.Config{
		AppName:  os.Getenv("FLY_HOST_APP"),
		APIToken: os.Getenv("FLY_API_TOKEN"),
		BaseURL:  os.Getenv("FLY_API_BASE_URL"),
	})

	handler := server.NewHandler(server.Config{
		HostID:    os.Getenv("ORCA_HOST_ID"),
		Provider:  provider,
		AuthToken: os.Getenv("CONTROLLER_AUTH_TOKEN"),
	})

	srv := &http.Server{
		Addr:              "0.0.0.0:" + port,
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second,
	}

	log.Printf("Lifecycle Controller listening on %s", srv.Addr)
	if err := srv.ListenAndServe(); err != nil {
		log.Fatalf("Lifecycle Controller stopped: %v", err)
	}
}
