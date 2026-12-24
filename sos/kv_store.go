package sos

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
)

// kvStoreSet atomically writes key=value into a JSON-backed local state file.
func kvStoreSet(path, key string, value any) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	store := map[string]any{}
	if raw, err := os.ReadFile(path); err == nil && len(raw) > 0 {
		if err := json.Unmarshal(raw, &store); err != nil {
			return fmt.Errorf("kv store %s is not a JSON object: %w", filepath.Base(path), err)
		}
	}
	store[key] = value
	encoded, err := json.MarshalIndent(store, "", "  ")
	if err != nil {
		return err
	}
	encoded = append(encoded, '\n')
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, encoded, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// kvStoreGet loads key from a JSON-backed local state file, returning defaultVal
// if the file or key does not exist and hasDefault is true.
func kvStoreGet(path, key string, defaultVal any, hasDefault bool) (any, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) && hasDefault {
			return defaultVal, nil
		}
		return nil, err
	}
	store := map[string]any{}
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &store); err != nil {
			return nil, fmt.Errorf("kv store %s is not a JSON object: %w", filepath.Base(path), err)
		}
	}
	if v, ok := store[key]; ok {
		return v, nil
	}
	if hasDefault {
		return defaultVal, nil
	}
	return nil, fmt.Errorf("key %q not found in %s", key, filepath.Base(path))
}
