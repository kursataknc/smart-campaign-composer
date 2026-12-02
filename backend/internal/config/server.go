package config

import (
	"errors"
	"os"
)

// Server is the API process configuration.
type Server struct {
	Addr        string
	DatabaseURL string
}

// LoadServer reads SERVER_ADDR (default :8080) and DATABASE_URL (required).
func LoadServer() (Server, error) {
	s := Server{Addr: ":8080", DatabaseURL: os.Getenv("DATABASE_URL")}
	if v := os.Getenv("SERVER_ADDR"); v != "" {
		s.Addr = v
	}
	if s.DatabaseURL == "" {
		return Server{}, errors.New("config: DATABASE_URL is required")
	}
	return s, nil
}
