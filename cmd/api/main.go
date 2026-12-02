package main

import (
	"log"
	"os"

	apphttp "github.com/pichead/backend-challenge/internal/adapter/http"
	"github.com/pichead/backend-challenge/internal/config"
)

func main() {
	cfg, err := config.Load(os.Getenv)
	if err != nil {
		log.Fatalf("invalid configuration: %v", err)
	}

	app := apphttp.NewApp()
	log.Fatal(app.Listen(":" + cfg.Port))
}
