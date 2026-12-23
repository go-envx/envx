//go:build e2e

package e2e_test

import (
	"encoding/base64"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// dataValue extracts the scalar value of key from a rendered Kubernetes
// manifest.
func dataValue(t *testing.T, manifest, key string) string {
	t.Helper()
	for _, line := range strings.Split(manifest, "\n") {
		trimmed := strings.TrimSpace(line)
		if prefix := key + ": "; strings.HasPrefix(trimmed, prefix) {
			return strings.TrimSpace(strings.TrimPrefix(trimmed, prefix))
		}
	}
	t.Fatalf("data key %q not found in manifest:\n%s", key, manifest)
	return ""
}

// TestPackThenRun verifies pack produces a bundle that run executes through the
// ordinary --config pipeline: it packs the basic workspace scoped to one
// environment, then runs a command from the bundle and confirms the merged
// environment reaches the child.
func TestPackThenRun(t *testing.T) {
	t.Parallel()

	cfg := basicWorkspace(t)
	dist := filepath.Join(t.TempDir(), "dist")
	mustEnvx(t, nil, "pack", "--config", cfg, "-e", "development", "--out", dist)

	// The bundle merges each project's includes into one file holding only the
	// selected environment's values.
	//nolint:gosec // path is test-local.
	packedBytes, err := os.ReadFile(filepath.Join(dist, "envx-api-core.yaml"))
	if err != nil {
		t.Fatalf("reading packed envx-api-core.yaml: %v", err)
	}
	packed := string(packedBytes)
	if !strings.Contains(packed, "host: dev-db.local") {
		t.Errorf("packed envx-api-core.yaml missing the development value:\n%s", packed)
	}
	if strings.Contains(packed, "prod") {
		t.Errorf("packed envx-api-core.yaml retained a production value:\n%s", packed)
	}

	// The bundle runs through the ordinary pipeline under --config.
	res := mustEnvx(t, nil, append([]string{
		"run", "--config", filepath.Join(dist, "envx.yaml"),
		"--env", "development", "--overload", "api-core", "--",
	}, helper(t, "printenv", "APP_NAME")...)...)
	if got := strings.TrimSpace(res.stdout); got != "api-core" {
		t.Errorf("child APP_NAME from bundle = %q, want api-core", got)
	}
}

// TestUndeclaredDefaultEnvironment verifies a misspelled default environment
// fails every command, so a bundle never silently runs another one.
func TestUndeclaredDefaultEnvironment(t *testing.T) {
	t.Parallel()

	work := t.TempDir()
	cfg := filepath.Join(work, "envx.yaml")
	writeYAML(t, cfg, `
		environments: [dev, prod]
		settings: {env: prdo}
		projects:
		  app:
		    includes: [app]
	`)
	writeYAML(t, filepath.Join(work, "app.yaml"), `
		foo: {dev: a, prod: b}
	`)
	dist := filepath.Join(work, "dist")
	for _, args := range [][]string{
		{"get", "app", "FOO", "--env", "dev"}, {"validate"}, {"pack", "--out", dist},
	} {
		res := envx(t, nil, append(args, "--config", cfg)...)
		if res.code == 0 ||
			!strings.Contains(res.stderr, `environment "prdo" is not declared`) {
			t.Errorf("envx %v exited %d, want an undeclared environment error\n%s",
				args, res.code, res.stderr)
		}
	}
	if _, err := os.Stat(dist); !os.IsNotExist(err) {
		t.Errorf("stat bundle = %v, want nothing published", err)
	}
}

// TestPackFiltersAndDecryptsSecrets is the end-to-end secret path: it packs a
// workspace with one encrypted, referenced secret and confirms the bundle store
// keeps only that secret (no public keys), fails closed without the private
// key, and decrypts at runtime with ENVX_PRIVATE_KEY.
func TestPackFiltersAndDecryptsSecrets(t *testing.T) {
	t.Parallel()

	cfg, privateKey := secretWorkspace(t)
	dist := filepath.Join(t.TempDir(), "dist")
	mustEnvx(t, nil, "pack", "--config", cfg, "-e", "production", "--out", dist)

	// The bundle store keeps only the referenced value and no public keys.
	//nolint:gosec // test-local path.
	store, err := os.ReadFile(filepath.Join(dist, "envx.secrets.yaml"))
	if err != nil {
		t.Fatalf("bundle store missing: %v", err)
	}
	if !strings.Contains(string(store), "api_key:") {
		t.Errorf("bundle store missing referenced secret:\n%s", store)
	}
	if strings.Contains(string(store), "public-keys") {
		t.Errorf("bundle store still carries public keys:\n%s", store)
	}

	// Without the private key, the reference fails closed.
	bundleCfg := filepath.Join(dist, "envx.yaml")
	runArgs := append([]string{
		"run", "--config", bundleCfg, "--env", "production", "app", "--",
	}, helper(t, "printenv", "API_KEY")...)
	if res := envx(t, nil, runArgs...); res.code == 0 {
		t.Error("run from bundle succeeded without a private key")
	}

	// With ENVX_PRIVATE_KEY, the bundle decrypts at runtime.
	res := mustEnvx(t, []string{privateKey}, runArgs...)
	if got := strings.TrimSpace(res.stdout); got != "s3cr3t" {
		t.Errorf("decrypted API_KEY = %q, want s3cr3t", got)
	}
}

// TestEmitK8sSplitDecrypts is the end-to-end Kubernetes path: it emits the k8s
// target with each slice and confirms the split — "--only secrets" emits a
// Secret carrying the decrypted secret value (base64-encoded) while "--only
// config" emits a ConfigMap carrying only the plain value.
func TestEmitK8sSplitDecrypts(t *testing.T) {
	t.Parallel()

	cfg, privateKey := secretWorkspace(t)
	env := []string{privateKey}

	// The Secret carries the decrypted, base64-encoded secret and not the plain
	// value.
	secretOut := mustEnvx(t, env,
		"emit", "--config", cfg, "--env", "production", "app",
		"--target", "k8s", "--only", "secrets", "--name", "app-secrets",
	).stdout
	wantData := "API_KEY: " + base64.StdEncoding.EncodeToString([]byte("s3cr3t"))
	if !strings.Contains(secretOut, wantData) {
		t.Errorf("Secret missing decrypted secret %q:\n%s", wantData, secretOut)
	}
	if strings.Contains(secretOut, "GREETING") {
		t.Errorf("Secret unexpectedly carries the plain value:\n%s", secretOut)
	}

	// The ConfigMap carries the plain value and not the secret.
	configOut := mustEnvx(t, env,
		"emit", "--config", cfg, "--env", "production", "app",
		"--target", "k8s", "--only", "config", "--name", "app-config",
	).stdout
	if !strings.Contains(configOut, "GREETING: hello") {
		t.Errorf("ConfigMap missing the plain value:\n%s", configOut)
	}
	for _, secret := range []string{"API_KEY", "s3cr3t"} {
		if strings.Contains(configOut, secret) {
			t.Errorf("ConfigMap leaked secret material %q:\n%s", secret, configOut)
		}
	}
}

// TestEmitK8sBundleDecrypts is the end-to-end bundle path: it emits a merged
// --bundle and confirms the single Secret data key holds a base64 JSON body
// carrying both the decrypted secret and the plain value — the shape an app
// volume-mounts and parses as one file.
func TestEmitK8sBundleDecrypts(t *testing.T) {
	t.Parallel()

	cfg, privateKey := secretWorkspace(t)
	out := mustEnvx(t, []string{privateKey},
		"emit", "--config", cfg, "--env", "production", "app",
		"--target", "k8s-bundle", "--name", "app", "--key", "app.json",
	).stdout
	if !strings.Contains(out, "kind: Secret") {
		t.Fatalf("bundle should be a Secret:\n%s", out)
	}
	decoded, err := base64.StdEncoding.DecodeString(dataValue(t, out, "app.json"))
	if err != nil {
		t.Fatalf("bundle body is not valid base64: %v", err)
	}
	for _, want := range []string{`"API_KEY": "s3cr3t"`, `"GREETING": "hello"`} {
		if !strings.Contains(string(decoded), want) {
			t.Errorf("bundle body missing %q:\n%s", want, decoded)
		}
	}
}

// TestLocalFiles verifies the machine-local env file feeds substitution,
// overrides declared keys for the child, and never reaches the child as a
// file-only variable, while the local keys file supplies decryption. It runs
// with both files at their default paths and with files selected by
// ENVX_LOCAL_ENV_PATH and ENVX_LOCAL_KEYS_PATH.
func TestLocalFiles(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		// place writes the files for the given private key and returns the
		// extra process environment.
		place func(t *testing.T, work, key string) []string
	}{
		{"default path", func(t *testing.T, work, key string) []string {
			writeFile(t, filepath.Join(work, "envx.local.env"),
				"REGION=eu\nDECLARED=from-file\nFILE_ONLY=f\n")
			writeFile(t, filepath.Join(work, "envx.local.keys"), key+"\n")
			return nil
		}},
		{
			"ENVX_LOCAL_ENV_PATH and ENVX_LOCAL_KEYS_PATH",
			func(t *testing.T, _, key string) []string {
				dir := t.TempDir()
				envPath := filepath.Join(dir, "machine.env")
				keysPath := filepath.Join(dir, "machine.keys")
				writeFile(t, envPath, "REGION=eu\nDECLARED=from-file\nFILE_ONLY=f\n")
				writeFile(t, keysPath, key+"\n")
				return []string{
					"ENVX_LOCAL_ENV_PATH=" + envPath,
					"ENVX_LOCAL_KEYS_PATH=" + keysPath,
				}
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			cfg, privateKey := secretWorkspace(t)
			work := filepath.Dir(cfg)
			writeYAML(t, filepath.Join(work, "env", "app.yaml"), `
				API_KEY: ${secret://app/api_key}
				URL: "api.${REGION}"
				DECLARED: ns
			`)

			key := strings.TrimPrefix(privateKey, "ENVX_PRIVATE_KEY=")
			if err := os.Remove(filepath.Join(work, "envx.local.keys")); err != nil {
				t.Fatal(err)
			}
			env := tt.place(t, work, key)

			for name, want := range map[string]string{"URL": "api.eu", "API_KEY": "s3cr3t"} {
				res := mustEnvx(t, env,
					"get", "--config", cfg, "--env", "production", "app", name, "--reveal")
				if !strings.Contains(res.stdout, want) {
					t.Errorf("get %s = %q, want it to contain %q", name, res.stdout, want)
				}
			}

			runArgs := func(name string) []string {
				return append([]string{
					"run", "--config", cfg, "--env", "production", "app", "--",
				}, helper(t, "printenv", name)...)
			}
			res := mustEnvx(t, env, runArgs("DECLARED")...)
			if got := strings.TrimSpace(res.stdout); got != "from-file" {
				t.Errorf("child DECLARED = %q, want from-file", got)
			}
			if res := envx(t, env, runArgs("FILE_ONLY")...); res.code != 1 {
				t.Errorf("printenv FILE_ONLY exit %d, want 1", res.code)
			}
		})
	}
}

// TestRunExitStatus verifies the child's exit status becomes envx's own, and a
// command that cannot start reports its cause on stderr with exit 127.
func TestRunExitStatus(t *testing.T) {
	t.Parallel()

	cfg := basicWorkspace(t)

	t.Run("child status", func(t *testing.T) {
		t.Parallel()
		res := envx(t, nil, append(
			[]string{"run", "--config", cfg, "api-core", "--"},
			helper(t, "exit", "7")...,
		)...)
		if res.code != 7 {
			t.Errorf("exit %d, want 7\nstderr:\n%s", res.code, res.stderr)
		}
	})

	t.Run("command not found", func(t *testing.T) {
		t.Parallel()
		res := envx(t, nil, "run", "--config", cfg, "api-core", "--", "envx-no-such-cmd")
		if res.code != 127 {
			t.Errorf("exit %d, want 127", res.code)
		}
		if !strings.HasPrefix(res.stderr, "envx: ") ||
			!strings.Contains(res.stderr, "envx-no-such-cmd") {
			t.Errorf("stderr = %q, want envx-prefixed start failure", res.stderr)
		}
	})
}
