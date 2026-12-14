package main

import (
	"context"
	"fmt"
	"time"

	"github.com/abnormisdictum/odrerir/internal/config"
	"github.com/abnormisdictum/odrerir/internal/db"
)

// migrate connects as the schema owner, applies migrations and sets up the
// least-privilege role the server uses. The server never sees the owner password.
func migrate() error {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	url := config.Env("ODRERIR_DB_OWNER_URL", "")
	ca := config.Env("ODRERIR_DB_CA_FILE", "")
	ownerPW, err := config.ReadSecret("ODRERIR_DB_OWNER_PASSWORD_FILE")
	if err != nil {
		return err
	}
	appPW, err := config.ReadSecret("ODRERIR_DB_APP_PASSWORD_FILE")
	if err != nil {
		return err
	}
	for i := 0; ; i++ { // the database may still be starting
		p, err := db.Pool(ctx, url, ownerPW, ca)
		if err == nil {
			defer p.Close()
			if err := db.Migrate(ctx, p, appPW); err != nil {
				return err
			}
			fmt.Println("migrations applied")
			return nil
		}
		if i == 30 {
			return err
		}
		fmt.Println("waiting for database:", err)
		time.Sleep(2 * time.Second)
	}
}
