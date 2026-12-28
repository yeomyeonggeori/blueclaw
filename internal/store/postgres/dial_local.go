//go:build !js

package postgres

import "github.com/jackc/pgx/v5"

func dialThroughTheHost(*pgx.ConnConfig) {}
