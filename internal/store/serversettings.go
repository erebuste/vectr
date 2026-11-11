package store

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"

	"github.com/jackc/pgx/v5"
)

type ServerSettings struct {
	Route             string            `json:"route"`
	RandomLength      int               `json:"randomLength"`
	AssumeMime        bool              `json:"assumeMime"`
	StripGPS          bool              `json:"stripGps"`
	DisabledExt       []string          `json:"disabledExt"`
	MaxUploadBytes    int64             `json:"maxUploadBytes"`
	DefaultExpiration string            `json:"defaultExpiration"`
	NameFormat        string            `json:"nameFormat"`
	DatePattern       string            `json:"datePattern"`
	WordCount         int               `json:"wordCount"`
	WordSeparator     string            `json:"wordSeparator"`
	Convert           string            `json:"convert"`
	RateLimit         RateLimitSettings `json:"rateLimit"`
	// RetiredRoutes are earlier file routes; their links 404. Stored under its own key,
	// never shown to or set by the admin.
	RetiredRoutes []string `json:"-"`
}

type RateLimitSettings struct {
	Enabled       bool     `json:"enabled"`
	AdminBypass   bool     `json:"adminBypass"`
	Max           int      `json:"max"`
	WindowSeconds int      `json:"windowSeconds"`
	GuessMax      int      `json:"guessMax"`
	AllowList     []string `json:"allowList"`
}

// DefaultServerSettings also supplies defaults when an older database lacks fields.
func DefaultServerSettings() ServerSettings {
	return ServerSettings{
		Route: "/i", RandomLength: 8, AssumeMime: true, DisabledExt: []string{},
		MaxUploadBytes: 10737418240, NameFormat: "random", DatePattern: "YYYY-MM-DD_HH-mm-ss",
		WordCount: 2, WordSeparator: "-", Convert: "png",
		RateLimit: RateLimitSettings{Enabled: true, AdminBypass: true, Max: 10,
			WindowSeconds: 60, GuessMax: 60, AllowList: []string{}},
	}
}

func (s *Store) ServerSettings(ctx context.Context) (ServerSettings, error) {
	settings := DefaultServerSettings()
	// One statement gives a consistent snapshot of both rows. The legacy size key
	// remains authoritative for existing installations and tooling.
	rows, err := s.Pool.Query(ctx, "SELECT key, value FROM settings WHERE key IN ('server_settings', 'max_upload_bytes', 'retired_routes')")
	if err != nil {
		return settings, err
	}
	defer rows.Close()
	var limit string
	for rows.Next() {
		var key, value string
		if err := rows.Scan(&key, &value); err != nil {
			return settings, err
		}
		if key == "max_upload_bytes" {
			limit = value
		} else if key == "retired_routes" {
			if err := json.Unmarshal([]byte(value), &settings.RetiredRoutes); err != nil {
				return settings, fmt.Errorf("decode retired routes: %w", err)
			}
		} else if err := json.Unmarshal([]byte(value), &settings); err != nil {
			return settings, fmt.Errorf("decode server settings: %w", err)
		}
	}
	if err := rows.Err(); err != nil {
		return settings, err
	}
	if limit != "" {
		settings.MaxUploadBytes, err = strconv.ParseInt(limit, 10, 64)
		if err != nil {
			return settings, fmt.Errorf("decode max upload bytes: %w", err)
		}
	}
	if settings.DisabledExt == nil {
		settings.DisabledExt = []string{}
	}
	if settings.RateLimit.AllowList == nil {
		settings.RateLimit.AllowList = []string{}
	}
	return settings, nil
}

func (s *Store) SetServerSettings(ctx context.Context, settings ServerSettings) error {
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if err := setServerSettings(ctx, tx, settings); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func setServerSettings(ctx context.Context, tx pgx.Tx, settings ServerSettings) error {
	b, err := json.Marshal(settings)
	if err != nil {
		return err
	}
	retired, err := json.Marshal(settings.RetiredRoutes)
	if err != nil {
		return err
	}
	for _, kv := range [][2]string{{"server_settings", string(b)}, {"max_upload_bytes", strconv.FormatInt(settings.MaxUploadBytes, 10)},
		{"retired_routes", string(retired)}} {
		if _, err := tx.Exec(ctx, `INSERT INTO settings (key, value) VALUES ($1, $2)
			ON CONFLICT (key) DO UPDATE SET value = EXCLUDED.value`, kv[0], kv[1]); err != nil {
			return err
		}
	}
	return nil
}
