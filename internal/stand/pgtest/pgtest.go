// Package pgtest gives tests a PostgreSQL database of their own when GOCKPIT_TEST_DATABASE names a server for that:
//
//	GOCKPIT_TEST_DATABASE=postgres://postgres:postgres@127.0.0.1:5432/postgres go test ./...
package pgtest

import (
	"context"
	"net/url"
	"os"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/boracomet/gockpit/internal/core"
)

// New makes an empty database and returns its address, "" when no server was named.
func New() (address string, drop func(), err error) {
	server := os.Getenv("GOCKPIT_TEST_DATABASE")
	if server == "" {
		return "", func() {}, nil
	}
	u, err := url.Parse(server)
	if err != nil {
		return "", nil, err
	}
	name := "gockpit_test_" + core.Secret(8)
	do := func(q string) error {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		c, err := pgx.Connect(ctx, server)
		if err != nil {
			return err
		}
		defer c.Close(ctx)
		_, err = c.Exec(ctx, q)
		return err
	}
	if err := do("CREATE DATABASE " + name); err != nil {
		return "", nil, err
	}
	u.Path = "/" + name
	return u.String(), func() { _ = do("DROP DATABASE " + name + " WITH (FORCE)") }, nil
}
