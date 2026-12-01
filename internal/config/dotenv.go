package config

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"strings"
)

var settings = map[string]bool{
	"HUEGO_CONFIG_DIR": true,
	"HUEGO_BRIDGE_IP":  true,
	"HUEGO_APP_KEY":    true,
	"HUEGO_CLIENT_KEY": true,
}

func loadDotEnv() (map[string]string, error) {
	values := make(map[string]string)
	f, err := os.Open(".env")
	if errors.Is(err, os.ErrNotExist) {
		return values, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read .env: %w", err)
	}
	defer func() { _ = f.Close() }()

	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		key, value, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		key = strings.TrimSpace(key)
		value = strings.Trim(strings.TrimSpace(value), `"'`)
		if _, set := values[key]; settings[key] && !set {
			values[key] = value
		}
	}
	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("read .env: %w", err)
	}
	return values, nil
}

func setting(dotenv map[string]string, name string) string {
	if v, ok := os.LookupEnv(name); ok {
		return v
	}
	return dotenv[name]
}
