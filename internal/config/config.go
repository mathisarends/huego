package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

const (
	dirName    = "huego"
	bridgeFile = "bridge.json"
)

// ErrNotConfigured means neither a saved bridge nor the environment
// provides a bridge IP and app key.
var ErrNotConfigured = errors.New("no Hue bridge configured: run `huego setup` or set HUEGO_BRIDGE_IP and HUEGO_APP_KEY")

var (
	ErrConfigUnreadable = errors.New("cannot read configuration")
	ErrConfigInvalid    = errors.New("invalid bridge configuration")
)

type Bridge struct {
	IP        string `json:"bridge_ip"`
	AppKey    string `json:"app_key"`
	ClientKey string `json:"client_key,omitempty"`
}

// Dir returns the directory huego stores its bridge config in.
// HUEGO_CONFIG_DIR overrides the OS default, which is mainly useful for tests.
func Dir() (string, error) {
	dotenv, err := loadDotEnv()
	if err != nil {
		return "", fmt.Errorf("%w: %w", ErrConfigUnreadable, err)
	}
	dir, err := configDir(dotenv)
	if err != nil {
		return "", fmt.Errorf("%w: %w", ErrConfigUnreadable, err)
	}
	return dir, nil
}

func configDir(dotenv map[string]string) (string, error) {
	if v := setting(dotenv, "HUEGO_CONFIG_DIR"); v != "" {
		return v, nil
	}

	base, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(base, dirName), nil
}

// BridgePath returns the file setup saves the bridge address and keys to.
func BridgePath() (string, error) {
	dir, err := Dir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, bridgeFile), nil
}

func LoadBridge() (Bridge, error) {
	dotenv, err := loadDotEnv()
	if err != nil {
		return Bridge{}, fmt.Errorf("%w: %w", ErrConfigUnreadable, err)
	}
	override := Bridge{
		IP:        setting(dotenv, "HUEGO_BRIDGE_IP"),
		AppKey:    setting(dotenv, "HUEGO_APP_KEY"),
		ClientKey: setting(dotenv, "HUEGO_CLIENT_KEY"),
	}
	if override.IP != "" && override.AppKey != "" {
		return override, nil
	}

	dir, err := configDir(dotenv)
	if err != nil {
		return Bridge{}, fmt.Errorf("%w: %w", ErrConfigUnreadable, err)
	}
	path := filepath.Join(dir, bridgeFile)
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return Bridge{}, ErrNotConfigured
	}
	if err != nil {
		return Bridge{}, fmt.Errorf("%w: %w", ErrConfigUnreadable, err)
	}
	var bridge *Bridge
	if err := json.Unmarshal(data, &bridge); err != nil || bridge == nil {
		return Bridge{}, fmt.Errorf("%w at %s; run `huego setup` again", ErrConfigInvalid, path)
	}

	if override.IP != "" {
		bridge.IP = override.IP
	}
	if override.AppKey != "" {
		bridge.AppKey = override.AppKey
	}
	if override.ClientKey != "" {
		bridge.ClientKey = override.ClientKey
	}
	if bridge.IP == "" || bridge.AppKey == "" {
		return Bridge{}, fmt.Errorf("%w at %s: bridge_ip and app_key are required", ErrConfigInvalid, path)
	}
	return *bridge, nil
}

func SaveBridge(bridge Bridge) error {
	path, err := BridgePath()
	if err != nil {
		return err
	}
	return SaveBridgeAt(path, bridge)
}

func SaveBridgeAt(path string, bridge Bridge) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	temp, err := os.CreateTemp(dir, ".bridge-*.tmp")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(temp.Name()) }()
	defer func() { _ = temp.Close() }()

	encoder := json.NewEncoder(temp)
	encoder.SetIndent("", "  ")
	if err := encoder.Encode(bridge); err != nil {
		return err
	}
	if err := temp.Sync(); err != nil {
		return err
	}
	if err := temp.Close(); err != nil {
		return err
	}
	return os.Rename(temp.Name(), path)
}
