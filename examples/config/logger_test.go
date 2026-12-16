package config

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	baseconfig "github.com/lazygo/lazygo/config"
	"github.com/lazygo/pkg/logger"
)

func TestLoggerConfigEndToEnd(t *testing.T) {
	data, err := os.ReadFile("../config.toml")
	if err != nil {
		t.Fatal(err)
	}
	base, err := baseconfig.Toml(data)
	if err != nil {
		t.Fatal(err)
	}
	tempDir := t.TempDir()
	if err := base.Load("logger", func(conf Logger) error {
		for instanceIndex := range conf.Instances {
			for backendIndex := range conf.Instances[instanceIndex].Backends {
				backend := &conf.Instances[instanceIndex].Backends[backendIndex]
				if backend.Adapter == "file" {
					backend.Option["filename"] = filepath.Join(tempDir, backend.Name+".log")
				}
			}
		}
		return logger.Init(conf.Instances, conf.DefaultName)
	}); err != nil {
		t.Fatal(err)
	}

	app, err := logger.Default()
	if err != nil {
		t.Fatal(err)
	}
	app.Info("config info")
	app.Warn("config warning")
	access, err := logger.Instance("access")
	if err != nil {
		t.Fatal(err)
	}
	access.Info("config access")
	if err := logger.Close(context.Background()); err != nil {
		t.Fatal(err)
	}

	assertFileContent(t, filepath.Join(tempDir, "app-file.log"), "config info", "config warning")
	assertFileContent(t, filepath.Join(tempDir, "error-file.log"), "config warning", "config info")
	assertFileContent(t, filepath.Join(tempDir, "access-file.log"), "config access", "config warning")
}

func assertFileContent(t *testing.T, filename, contains, excludes string) {
	t.Helper()
	data, err := os.ReadFile(filename)
	if err != nil {
		t.Fatal(err)
	}
	content := string(data)
	if !strings.Contains(content, contains) {
		t.Fatalf("%s does not contain %q: %s", filename, contains, content)
	}
	if strings.Contains(content, excludes) {
		t.Fatalf("%s unexpectedly contains %q: %s", filename, excludes, content)
	}
}
