package main

import (
	"context"
	"log"
	"net/http"
	"os"
	"time"

	"keel/internal/auth"
	"keel/internal/blob"
	"keel/internal/platform/db"
	"keel/internal/server"
)

func main() {
	ctx := context.Background()

	if os.Getenv("APP_ENV") != "dev" {
		log.Fatal("APP_ENV 不是 dev：尚未提供正式的身分驗證，拒絕使用 DevVerifier")
	}
	port := os.Getenv("PORT")
	if port == "" {
		port = "8080"
	}

	if url := os.Getenv("MIGRATE_DATABASE_URL"); url != "" {
		if err := db.Migrate(ctx, url); err != nil {
			log.Fatalf("migrate: %v", err)
		}
	} else {
		log.Printf("MIGRATE_DATABASE_URL 未設定，略過 migration")
	}
	pool, err := db.Open(ctx, os.Getenv("DATABASE_URL"))
	if err != nil {
		log.Fatalf("open db: %v", err)
	}
	defer pool.Close()

	blobDir := os.Getenv("BLOB_DIR")
	if blobDir == "" {
		blobDir = "./var/blobs"
	}

	srv := &http.Server{
		Addr:              ":" + port,
		Handler:           server.New(pool, auth.DevVerifier{}, server.WithBlob(blob.Local{Dir: blobDir})),
		ReadHeaderTimeout: 10 * time.Second,
	}
	log.Printf("listening on :%s", port)
	log.Fatal(srv.ListenAndServe())
}
