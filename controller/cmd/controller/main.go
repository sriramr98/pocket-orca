// Command controller runs the Lifecycle Controller HTTP server.
package main

import (
	"context"
	"fmt"
	"log"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	awsctrl "github.com/hosted-orca/controller/aws"
	"github.com/hosted-orca/controller/fly"
	"github.com/hosted-orca/controller/hosthelper"
	"github.com/hosted-orca/controller/server"
	"github.com/hosted-orca/controller/store"
)

func main() {
	port := os.Getenv("PORT")
	if port == "" {
		port = "8080"
	}

	handler, err := newControllerHandler(os.Getenv)
	if err != nil {
		log.Fatalf("Initialize Lifecycle Controller: %v", err)
	}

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

func newControllerHandler(getenv func(string) string) (http.Handler, error) {
	switch providerKind := strings.ToLower(strings.TrimSpace(getenv("HOST_PROVIDER"))); providerKind {
	case "", "fly":
	case "aws":
		return awsctrl.NewControllerHandler(context.Background(), getenv)
	default:
		return nil, fmt.Errorf("unsupported HOST_PROVIDER %q", providerKind)
	}

	dataDir := getenv("CONTROLLER_DATA_DIR")
	if dataDir == "" {
		dataDir = "./data"
	}

	st, err := store.Open(dataDir)
	if err != nil {
		return nil, err
	}
	if err := st.SeedHostMetadata(getenv("ORCA_HOST_ID"), getenv("ORCA_VOLUME_ID")); err != nil {
		return nil, err
	}
	if secretHash := getenv("CONTROLLER_PAIRING_SECRET_HASH"); secretHash != "" {
		if err := st.SeedPairingSecretHash(secretHash); err != nil {
			return nil, err
		}
	} else if secret := getenv("CONTROLLER_PAIRING_SECRET"); secret != "" {
		if err := st.SeedPairingSecret(secret); err != nil {
			return nil, err
		}
	}

	volumeSizeGB := 0
	if rawSize := strings.TrimSpace(getenv("ORCA_VOLUME_SIZE_GB")); rawSize != "" {
		if parsed, err := strconv.Atoi(rawSize); err == nil && parsed > 0 {
			volumeSizeGB = parsed
		}
	}

	provider := fly.NewProvider(fly.Config{
		AppName:      getenv("FLY_HOST_APP"),
		APIToken:     getenv("FLY_API_TOKEN"),
		BaseURL:      getenv("FLY_API_BASE_URL"),
		Region:       getenv("FLY_REGION"),
		HostImage:    getenv("ORCA_HOST_IMAGE"),
		VolumeSizeGB: volumeSizeGB,
	})

	var helper server.HelperClient
	if helperToken := strings.TrimSpace(getenv("ORCA_HOST_HELPER_TOKEN")); helperToken != "" {
		helper = hosthelper.NewClient(getenv("FLY_HOST_APP"), helperToken, getenv("ORCA_HOST_HELPER_URL"))
	}

	return server.NewHandler(server.Config{
		HostID:     getenv("ORCA_HOST_ID"),
		VolumeID:   getenv("ORCA_VOLUME_ID"),
		HostApp:    getenv("FLY_HOST_APP"),
		Region:     getenv("FLY_REGION"),
		Provider:   provider,
		HostHelper: helper,
		Store:      st,
	}), nil
}
