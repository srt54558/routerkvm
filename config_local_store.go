package kvm

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

func SaveConfig() error {
	return saveConfig(configPath)
}

func saveConfig(path string) error {
	configLock.Lock()
	defer configLock.Unlock()

	if configRemoved {
		return errors.New("the config was removed by a factory reset")
	}

	logger.Trace().Str("path", path).Msg("Saving config")

	if err := writeConfigFile(path); err != nil {
		return err
	}

	logger.Info().Str("path", path).Msg("config saved")
	return nil
}

func writeConfigFile(path string) error {
	tmp := path + ".tmp"
	file, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return fmt.Errorf("failed to create config file: %w", err)
	}
	defer file.Close()

	encoder := json.NewEncoder(file)
	encoder.SetIndent("", "  ")
	if err := encoder.Encode(config); err != nil {
		return fmt.Errorf("failed to encode config: %w", err)
	}
	if err := file.Sync(); err != nil {
		return fmt.Errorf("failed to write config: %w", err)
	}
	if err := os.Rename(tmp, path); err != nil {
		return fmt.Errorf("failed to replace config: %w", err)
	}

	// The new config is in place, so a failure here is not a failed save.
	if err := syncDirectory(filepath.Dir(path)); err != nil {
		logger.Warn().Err(err).Str("path", path).Msg("failed to sync the config directory")
	}
	return nil
}

func syncDirectory(path string) error {
	dir, err := os.Open(path)
	if err != nil {
		return err
	}
	defer dir.Close()
	return dir.Sync()
}
