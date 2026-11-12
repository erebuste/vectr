// Package config reads the server settings from the environment.
package config

import (
	"errors"
	"fmt"
	"net"
	"os"
	"strconv"
	"strings"
)

type Config struct {
	DatabaseURL    string
	DataDir        string
	Listen         string
	ChunkBytes     int64
	AdminUser      string
	AdminPassword  string
	TrustedProxies []*net.IPNet // peers whose X-Forwarded-For is believed
	ImportRoot     string       // the panel's Zipline import reads only below this folder
}

// DefaultImportRoot is where the Compose file mounts Zipline's uploads for the panel import.
const DefaultImportRoot = "/import"

func Load() (Config, error) {
	c := Config{
		DatabaseURL:   os.Getenv("DATABASE_URL"),
		DataDir:       env("DATA_DIR", "/data"),
		Listen:        env("LISTEN", ":8200"),
		AdminUser:     os.Getenv("VECTR_ADMIN_USER"),
		AdminPassword: os.Getenv("VECTR_ADMIN_PASSWORD"),
		ImportRoot:    env("VECTR_IMPORT_ROOT", DefaultImportRoot),
	}
	if c.DatabaseURL == "" {
		return c, errors.New("DATABASE_URL is not set")
	}
	n, err := strconv.ParseInt(env("VECTR_CHUNK_BYTES", "16777216"), 10, 64)
	if err != nil || n <= 0 {
		return c, fmt.Errorf("VECTR_CHUNK_BYTES must be a positive whole number of bytes")
	}
	c.ChunkBytes = n
	for _, s := range strings.Split(env("VECTR_TRUSTED_PROXIES", DefaultTrustedProxies), ",") {
		if s = strings.TrimSpace(s); s == "" {
			continue
		}
		_, nw, err := net.ParseCIDR(s)
		if err != nil {
			return c, fmt.Errorf("VECTR_TRUSTED_PROXIES: %q is not a CIDR range", s)
		}
		c.TrustedProxies = append(c.TrustedProxies, nw)
	}
	return c, nil
}

func env(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

// DefaultTrustedProxies: private and loopback ranges, where a reverse proxy normally sits.
const DefaultTrustedProxies = "127.0.0.0/8,10.0.0.0/8,172.16.0.0/12,192.168.0.0/16,::1/128,fc00::/7"
