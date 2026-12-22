package cli

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestEnsureConfigFilePath(t *testing.T) {
	t.Run("default path creates acul_config directory", func(t *testing.T) {
		tmpDir := t.TempDir()
		origDir, err := os.Getwd()
		require.NoError(t, err)
		require.NoError(t, os.Chdir(tmpDir))
		t.Cleanup(func() { _ = os.Chdir(origDir) })

		input := &aculConfigInput{screenName: "login-id"}
		c := &cli{renderer: testRenderer()}

		require.NoError(t, ensureConfigFilePath(input, c))
		assert.Equal(t, "acul_config/login-id.json", input.filePath)
		assert.DirExists(t, filepath.Join(tmpDir, "acul_config"))
	})

	t.Run("nested custom file path creates parent directories", func(t *testing.T) {
		tmpDir := t.TempDir()
		origDir, err := os.Getwd()
		require.NoError(t, err)
		require.NoError(t, os.Chdir(tmpDir))
		t.Cleanup(func() { _ = os.Chdir(origDir) })

		target := filepath.Join(tmpDir, "nested", "dir", "settings.json")
		input := &aculConfigInput{screenName: "login-id", filePath: target}
		c := &cli{renderer: testRenderer()}

		require.NoError(t, ensureConfigFilePath(input, c))
		assert.Equal(t, target, input.filePath)
		assert.DirExists(t, filepath.Dir(target))
		assert.NoDirExists(t, filepath.Join(tmpDir, "acul_config"))
		require.NoError(t, os.WriteFile(input.filePath, []byte(`{}`), 0644))
	})

	t.Run("file in current directory does not create acul_config", func(t *testing.T) {
		tmpDir := t.TempDir()
		origDir, err := os.Getwd()
		require.NoError(t, err)
		require.NoError(t, os.Chdir(tmpDir))
		t.Cleanup(func() { _ = os.Chdir(origDir) })

		input := &aculConfigInput{screenName: "login-id", filePath: "settings.json"}
		c := &cli{renderer: testRenderer()}

		require.NoError(t, ensureConfigFilePath(input, c))
		assert.Equal(t, "settings.json", input.filePath)
		assert.NoDirExists(t, filepath.Join(tmpDir, "acul_config"))
	})
}
