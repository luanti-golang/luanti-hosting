package db

import (
	"database/sql"
	"fmt"
	"net/url"
	"os"

	_ "github.com/jackc/pgx/v5/stdlib" // registers the "pgx" database/sql driver
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// DSNFromEnv builds a postgres URL from the standard PG* variables.
func DSNFromEnv() string {
	u := url.URL{
		Scheme: "postgres",
		User:   url.UserPassword(os.Getenv("PGUSER"), os.Getenv("PGPASSWORD")),
		Host:   fmt.Sprintf("%s:%s", os.Getenv("PGHOST"), envOr("PGPORT", "5432")),
		Path:   "/" + os.Getenv("PGDATABASE"),
	}
	q := u.Query()
	q.Set("sslmode", envOr("PGSSLMODE", "disable"))
	u.RawQuery = q.Encode()
	return u.String()
}

// Init opens the database once and returns both the plain handle (for migrations)
// and a gorm handle sharing the same connection pool.
func Init(dsn string) (*sql.DB, *gorm.DB, error) {
	sqlDB, err := sql.Open("pgx", dsn)
	if err != nil {
		return nil, nil, fmt.Errorf("sql.Open: %w", err)
	}
	if err = sqlDB.Ping(); err != nil {
		sqlDB.Close()
		return nil, nil, fmt.Errorf("ping: %w", err)
	}

	g, err := gorm.Open(postgres.New(postgres.Config{Conn: sqlDB}), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Warn),
	})
	if err != nil {
		sqlDB.Close()
		return nil, nil, fmt.Errorf("gorm.Open: %w", err)
	}
	return sqlDB, g, nil
}

func envOr(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}
