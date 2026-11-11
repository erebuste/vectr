// Package config reads the server settings from the environment.
package config

import (
	"errors"
	"fmt"
	"os"
	"strconv"
)

type Config struct {
	DatabaseURL   string
	DataDir       string
	Listen        string
	ChunkBytes    int64
	AdminUser     string
	AdminPassword string
}

func Load() (Config, error) {
	c := Config{
		DatabaseURL:   os.Getenv("DATABASE_URL"),
		DataDir:       env("DATA_DIR", "/data"),
		Listen:        env("LISTEN", ":8200"),
		AdminUser:     os.Getenv("VECTR_ADMIN_USER"),
		AdminPassword: os.Getenv("VECTR_ADMIN_PASSWORD"),
	}
	if c.DatabaseURL == "" {
		return c, errors.New("DATABASE_URL is not set")
	}
	n, err := strconv.ParseInt(env("VECTR_CHUNK_BYTES", "16777216"), 10, 64)
	if err != nil || n <= 0 {
		return c, fmt.Errorf("VECTR_CHUNK_BYTES must be a positive whole number of bytes")
	}
	c.ChunkBytes = n
	return c, nil
}

func env(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}
