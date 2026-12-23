//go:build e2e

package e2e_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// validateFinding represents one finding decoded from validate JSON output.
type validateFinding struct {
	// Severity is the finding severity level.
	Severity string `json:"severity"`
	// Project is the project name associated with the finding.
	Project string `json:"project"`
	// Environment is the environment name associated with the finding.
	Environment string `json:"environment"`
	// Key is the variable, secret, or group key associated with the finding.
	Key string `json:"key"`
	// YAMLKey is the variable's key as written in its namespace file.
	YAMLKey string `json:"yamlKey"`
	// Source is the "file:line" that declares the variable.
	Source string `json:"source"`
	// Code is the machine-readable validation check code.
	Code string `json:"code"`
	// Message is the human-readable finding description.
	Message string `json:"message"`
}

// validateSummary represents the aggregate counts in validate JSON output.
type validateSummary struct {
	// Failed reports whether validation failed under the active policy.
	Failed bool `json:"failed"`
	// Errors is the total number of error-level findings.
	Errors int `json:"errors"`
	// Warnings is the total number of warning-level findings.
	Warnings int `json:"warnings"`
}

// validateReport represents the top-level JSON report emitted by validate.
type validateReport struct {
	// Summary holds the aggregate validation outcome and finding counts.
	Summary validateSummary `json:"summary"`
	// Findings lists every validation finding produced by the run.
	Findings []validateFinding `json:"findings"`
}

// runValidateJSON runs "envx validate --output=json" with extra args and
// decodes the JSON report alongside the process exit code.
func runValidateJSON(
	t *testing.T, env []string, cfg string, extra ...string,
) (report validateReport, exitCode int) {
	t.Helper()
	args := append([]string{"validate", "--config", cfg, "--output=json"}, extra...)
	res := envx(t, env, args...)
	if err := json.Unmarshal([]byte(res.stdout), &report); err != nil {
		t.Fatalf(
			"validate output is not valid JSON (exit %d): %v\nstdout:\n%s\nstderr:\n%s",
			res.code, err, res.stdout, res.stderr,
		)
	}
	return report, res.code
}

// hasFinding reports whether report contains a finding matching code and key
// (when key is non-empty).
func hasFinding(report validateReport, code, key string) bool {
	return slices.ContainsFunc(report.Findings, func(f validateFinding) bool {
		return f.Code == code && (key == "" || f.Key == key)
	})
}

// TestValidateCleanWorkspace verifies a valid workspace with encrypted,
// referenced secrets passes validation with zero findings.
func TestValidateCleanWorkspace(t *testing.T) {
	t.Parallel()

	cfg, privateKey := secretWorkspace(t)
	report, code := runValidateJSON(t, []string{privateKey}, cfg)
	if code != 0 || report.Summary.Failed || len(report.Findings) != 0 {
		t.Fatalf("clean workspace failed validation: exit %d, report %+v", code, report)
	}
}

// TestValidateEnvResolutionChecks verifies every environment-resolution check
// end to end against real YAML files on disk.
func TestValidateEnvResolutionChecks(t *testing.T) {
	t.Parallel()

	t.Run("substitution and secret reference checks", func(t *testing.T) {
		t.Parallel()
		work := t.TempDir()
		cfg := filepath.Join(work, "envx.yaml")
		writeYAML(t, cfg, `
			environments: [development]
			projects:
			  app:
			    includes: [env/app]
		`)
		writeYAML(t, filepath.Join(work, "env", "app.yaml"), `
			CYCLE_A: "${CYCLE_B}"
			CYCLE_B: "${CYCLE_A}"
			MISSING_VAR: "${DOES_NOT_EXIST}"
			DANGLING_SECRET: ${secret://app/missing}
			BAD_SECRET: ${secret://}
		`)

		report, code := runValidateJSON(t, nil, cfg)
		if code == 0 || !report.Summary.Failed {
			t.Fatalf("expected failure, got exit %d, report %+v", code, report)
		}

		want := []struct {
			code string
			key  string
		}{
			{"CIRCULAR_VARIABLE_REFERENCE", "CYCLE_A"},
			{"CIRCULAR_VARIABLE_REFERENCE", "CYCLE_B"},
			{"UNRESOLVED_VARIABLE_REFERENCE", "MISSING_VAR"},
			{"SECRET_REFERENCE_NOT_FOUND", "DANGLING_SECRET"},
			{"INVALID_SECRET_REFERENCE", "BAD_SECRET"},
		}
		for _, w := range want {
			if !hasFinding(report, w.code, w.key) {
				t.Errorf("missing finding %s for %s; got %+v", w.code, w.key, report.Findings)
			}
		}
	})

	t.Run("one bad reference never hides another", func(t *testing.T) {
		t.Parallel()
		work := t.TempDir()
		cfg := filepath.Join(work, "envx.yaml")
		writeYAML(t, cfg, `
			environments: [development]
			projects:
			  app:
			    includes: [env/app]
		`)
		writeYAML(t, filepath.Join(work, "env", "app.yaml"), `
			LOOP: "${LOOP}-${typo://c/z}-${NOWHERE}"
			JOINED: "${nope://a/x}-${nope://b/y}"
		`)

		for flag, want := range map[string]int{
			"--circular-variable-reference":   1,
			"--invalid-secret-reference":      3,
			"--unresolved-variable-reference": 1,
		} {
			report, code := runValidateJSON(t, nil, cfg, flag)
			if code == 0 || report.Summary.Errors != want {
				t.Errorf("%s: exit %d, findings %+v, want %d errors",
					flag, code, report.Findings, want)
			}
		}
	})

	t.Run("v3 schema and namespace conflict checks", func(t *testing.T) {
		t.Parallel()
		work := t.TempDir()
		cfg := filepath.Join(work, "envx.yaml")
		writeYAML(t, cfg, `
			environments: [development, production]
			projects:
			  app:
			    includes: [env/a, env/b]
		`)
		writeYAML(t, filepath.Join(work, "env", "a.yaml"), `
			port:
			  $type: port
			  development: 99999
			  production: 8080
			required_var:
			  $required: true
			  development: ok
			shared: from-a
		`)
		writeFile(t, filepath.Join(work, "env", "b.yaml"),
			"shared: from-b\n",
		)

		report, code := runValidateJSON(t, nil, cfg)
		if code == 0 || !report.Summary.Failed {
			t.Fatalf("expected failure, got exit %d, report %+v", code, report)
		}
		if !hasFinding(report, "INVALID_VARIABLE_VALUE", "PORT") {
			t.Errorf("missing INVALID_VARIABLE_VALUE for PORT; got %+v", report.Findings)
		}
		if !hasFinding(report, "MISSING_REQUIRED_VARIABLE", "REQUIRED_VAR") {
			t.Errorf(
				"missing MISSING_REQUIRED_VARIABLE for REQUIRED_VAR; got %+v",
				report.Findings,
			)
		}
		if !hasFinding(report, "NAMESPACE_KEY_CONFLICT", "SHARED") {
			t.Errorf("missing NAMESPACE_KEY_CONFLICT for SHARED; got %+v", report.Findings)
		}

		// Ambient host overrides must not mask invalid or missing namespace values.
		reportWithHost, codeWithHost := runValidateJSON(
			t, []string{"PORT=8080", "REQUIRED_VAR=from-host"}, cfg,
		)
		if codeWithHost == 0 || !reportWithHost.Summary.Failed {
			t.Fatalf("expected failure with host overrides, got exit %d", codeWithHost)
		}
		if !hasFinding(reportWithHost, "INVALID_VARIABLE_VALUE", "PORT") {
			t.Errorf(
				"host override hid INVALID_VARIABLE_VALUE for PORT; got %+v",
				reportWithHost.Findings,
			)
		}
		if !hasFinding(reportWithHost, "MISSING_REQUIRED_VARIABLE", "REQUIRED_VAR") {
			t.Errorf(
				"host override hid MISSING_REQUIRED_VARIABLE for REQUIRED_VAR; got %+v",
				reportWithHost.Findings,
			)
		}
	})

	t.Run("secretReferenceIsUnresolved on unreadable store", func(t *testing.T) {
		t.Parallel()
		work := t.TempDir()
		cfg := filepath.Join(work, "envx.yaml")
		writeYAML(t, cfg, `
			environments: [production]
			projects:
			  app:
			    includes: [env/app]
		`)
		writeFile(t, filepath.Join(work, "env", "app.yaml"),
			"API_KEY: ${secret://app/api_key}\n",
		)
		writeFile(t, filepath.Join(work, "envx.secrets.yaml"), ":\n  - [not valid yaml\n")

		report, code := runValidateJSON(
			t, nil, cfg, "--secret-reference-is-unresolved",
		)
		if code == 0 || !report.Summary.Failed {
			t.Fatalf("expected failure, got exit %d, report %+v", code, report)
		}
		if !hasFinding(report, "SECRET_REFERENCE_IS_UNRESOLVED", "API_KEY") {
			t.Errorf(
				"missing SECRET_REFERENCE_IS_UNRESOLVED for API_KEY; got %+v",
				report.Findings,
			)
		}
	})
}

// TestValidateSecretsStoreChecks verifies every secrets-store check end to end
// against real envx.secrets.yaml and key material.
func TestValidateSecretsStoreChecks(t *testing.T) {
	t.Parallel()

	t.Run("store and keypair checks", func(t *testing.T) {
		t.Parallel()
		cfg, privateKey := secretWorkspace(t)
		work := filepath.Dir(cfg)

		// Add a second group's keypair so we can test unavailable vs invalid keys.
		mustEnvx(t, nil, "keypair", "generate", "other", "--config", cfg)

		// Reference the encrypted key, the plaintext key, the unsupported and
		// group-mismatched keys, and the missing-public-key group's key; leave
		// "orphan" unreferenced.
		writeYAML(t, filepath.Join(work, "env", "app.yaml"), `
			API_KEY: ${secret://app/api_key}
			PLAIN: ${secret://app/plain}
			WRONG_ALG: ${secret://app/wrong_alg}
			WRONG_GROUP_ALG: ${secret://app/wrong_group_alg}
			STALE_KEY: ${secret://app/stale_key}
			NO_PUB: ${secret://nopub/token}
		`)

		// Append test records directly to envx.secrets.yaml while keeping the real
		// encrypted app/api_key and public keys intact.
		secretsPath := filepath.Join(work, "envx.secrets.yaml")
		mustEnvx(t, nil, "secrets", "set", "app", "orphan", "unused", "--config", cfg)

		// Read existing envx.secrets.yaml and add plaintext, unsupported-algorithm,
		// group-mismatched, unsupported public-key, and missing-public-key entries.
		mustEnvx(t, nil, "secrets", "set", "app", "plain", "plaintext-value", "--config", cfg)
		existing := readFileString(t, secretsPath)
		patched := replaceYAMLKey(
			t, existing, "public-keys:",
			"public-keys:\n  badpub: rot13-public-key:abc",
		)
		patched = replaceYAMLKey(t, patched, "plain:", "    plain: raw-plaintext") +
			"    wrong_alg: encrypted-naclbox:00000000:AAEC\n" +
			"    wrong_group_alg: encrypted-nacl-box:00000000:AAEC\n" +
			"    stale_key: encrypted-age-pq1:00000000:AAEC\n" +
			"  nopub:\n" +
			"    token: encrypted-age-pq1:00000000:AAEC\n"
		writeFile(t, secretsPath, patched)

		// ENVX_PRIVATE_KEY replaces the local keys file: app gets a key with its
		// keypair id but corrupt material; other has no key at all.
		parts := strings.SplitN(privateKey, ":", 3)
		env := []string{parts[0] + ":" + parts[1] + ":not-a-valid-age-pq1-key"}

		report, code := runValidateJSON(t, env, cfg)
		if code == 0 || !report.Summary.Failed {
			t.Fatalf("expected failure, got exit %d, report %+v", code, report)
		}

		want := []struct {
			code string
			key  string
		}{
			{"SECRET_IS_NOT_ENCRYPTED", "app/plain"},
			{"ALGORITHM_UNSUPPORTED", "badpub"},
			{"ALGORITHM_UNSUPPORTED", "app/wrong_alg"},
			{"ALGORITHM_UNSUPPORTED", "app/wrong_group_alg"},
			{"SECRET_KEYPAIR_MISMATCH", "app/stale_key"},
			{"SECRET_IS_NOT_REFERENCED", "app/orphan"},
			{"PUBLIC_KEY_IS_MISSING", "nopub"},
			{"PRIVATE_KEY_IS_INVALID", "app"},
		}
		for _, w := range want {
			if !hasFinding(report, w.code, w.key) {
				t.Errorf("missing finding %s for %s; got %+v", w.code, w.key, report.Findings)
			}
		}
		// PRIVATE_KEY_IS_UNAVAILABLE and ALGORITHM_MISMATCH default to off.
		if hasFinding(report, "PRIVATE_KEY_IS_UNAVAILABLE", "") {
			t.Errorf(
				"PRIVATE_KEY_IS_UNAVAILABLE should default to off; got %+v",
				report.Findings,
			)
		}
		if hasFinding(report, "ALGORITHM_MISMATCH", "") {
			t.Errorf("ALGORITHM_MISMATCH should default to off; got %+v", report.Findings)
		}
	})

	t.Run("algorithmMismatch opt-in and multi-cipher", func(t *testing.T) {
		t.Parallel()
		work := t.TempDir()
		cfg := filepath.Join(work, "envx.yaml")
		writeYAML(t, cfg, `
			environments: [production]
			secrets:
			  cipher: nacl-box
			projects:
			  app:
			    includes: [env/app]
		`)
		writeFile(t, filepath.Join(work, "env", "app.yaml"),
			"TOKEN: ${secret://legacy/token}\n",
		)
		mustEnvx(t, nil, "keypair", "generate", "legacy", "--config", cfg)
		mustEnvx(t, nil, "secrets", "set", "legacy", "token", "s3cr3t", "--config", cfg)

		// Switching the workspace cipher to age-pq1 keeps existing nacl-box
		// groups valid under default validate --strict.
		writeYAML(t, cfg, `
			environments: [production]
			secrets:
			  cipher: age-pq1
			projects:
			  app:
			    includes: [env/app]
		`)
		cleanReport, cleanCode := runValidateJSON(t, nil, cfg, "--strict")
		if cleanCode != 0 || cleanReport.Summary.Failed || len(cleanReport.Findings) != 0 {
			t.Fatalf(
				"multi-cipher workspace should pass validate --strict: exit %d, report %+v",
				cleanCode, cleanReport,
			)
		}

		// Opting into algorithmMismatch flags both the public key and stored secret.
		writeYAML(t, cfg, `
			environments: [production]
			secrets:
			  cipher: age-pq1
			validate:
			  algorithmMismatch: warn
			projects:
			  app:
			    includes: [env/app]
		`)
		warnReport, warnCode := runValidateJSON(t, nil, cfg)
		if warnCode != 0 || warnReport.Summary.Failed || warnReport.Summary.Warnings != 2 {
			t.Fatalf(
				"warn-only report should pass with 2 warnings: exit %d, report %+v",
				warnCode, warnReport,
			)
		}
		for _, key := range []string{"legacy", "legacy/token"} {
			if !hasFinding(warnReport, "ALGORITHM_MISMATCH", key) {
				t.Errorf(
					"missing ALGORITHM_MISMATCH for %s; got %+v",
					key, warnReport.Findings,
				)
			}
		}

		strictReport, strictCode := runValidateJSON(t, nil, cfg, "--strict")
		if strictCode == 0 || !strictReport.Summary.Failed {
			t.Fatalf(
				"strict report should fail on ALGORITHM_MISMATCH warning: exit %d, report %+v",
				strictCode, strictReport,
			)
		}

		// Rotating without --cipher defaults to secrets.cipher and clears
		// algorithmMismatch.
		rotRes := mustEnvx(
			t, nil, "keypair", "rotate", "legacy", "--config", cfg,
		)
		if !strings.Contains(rotRes.stdout, "cipher: nacl-box -> age-pq1") {
			t.Errorf("rotate output missing cipher transition:\n%s", rotRes.stdout)
		}
		afterReport, afterCode := runValidateJSON(t, nil, cfg, "--strict")
		if afterCode != 0 || afterReport.Summary.Failed || len(afterReport.Findings) != 0 {
			t.Fatalf(
				"validate --strict after --cipher migration should pass: exit %d, report %+v",
				afterCode, afterReport,
			)
		}
		got := mustEnvx(
			t, nil, "get", "--config", cfg, "--env", "production", "app", "TOKEN", "--reveal",
		)
		if strings.TrimSpace(got.stdout) != "s3cr3t" {
			t.Errorf("get TOKEN after migration = %q, want s3cr3t", got.stdout)
		}
	})

	t.Run("privateKeyIsUnavailable opt-in", func(t *testing.T) {
		t.Parallel()
		cfg, _ := secretWorkspace(t)
		work := filepath.Dir(cfg)

		writeYAML(t, cfg, `
			environments: [production]
			secrets:
			  cipher: age-pq1
			validate:
			  privateKeyIsUnavailable: warn
			projects:
			  app:
			    includes: [env/app]
		`)
		// Clear the local keys file so app's private key is unavailable.
		writeFile(t, filepath.Join(work, "envx.local.keys"), "")

		report, code := runValidateJSON(t, nil, cfg)
		if code != 0 || report.Summary.Failed {
			t.Fatalf(
				"warn-only report should pass without --strict: exit %d, report %+v",
				code, report,
			)
		}
		if !hasFinding(report, "PRIVATE_KEY_IS_UNAVAILABLE", "app") {
			t.Errorf("missing PRIVATE_KEY_IS_UNAVAILABLE for app; got %+v", report.Findings)
		}
	})
}

// TestValidateExternalProviderChecks verifies the external-provider checks
// reachable during validate without requiring any real external CLI.
func TestValidateExternalProviderChecks(t *testing.T) {
	t.Parallel()

	t.Run("externalProviderNotEnabled", func(t *testing.T) {
		t.Parallel()
		work := t.TempDir()
		cfg := filepath.Join(work, "envx.yaml")
		writeYAML(t, cfg, `
			environments: [production]
			projects:
			  app:
			    includes: [env/app]
		`)
		writeFile(t, filepath.Join(work, "env", "app.yaml"),
			"TOKEN: ${op://vault/item/field}\n",
		)

		report, code := runValidateJSON(t, nil, cfg)
		if code == 0 || report.Summary.Errors != 1 {
			t.Fatalf("expected one error, got exit %d, report %+v", code, report)
		}
		if !hasFinding(report, "EXTERNAL_PROVIDER_NOT_ENABLED", "TOKEN") {
			t.Errorf("missing EXTERNAL_PROVIDER_NOT_ENABLED for TOKEN; got %+v", report.Findings)
		}
	})

	t.Run("externalProviderNotEnabled for a bare reference", func(t *testing.T) {
		t.Parallel()
		work := t.TempDir()
		cfg := filepath.Join(work, "envx.yaml")
		manifest := `
			environments: [production]
			projects:
			  app:
			    includes: [env/app]
		`
		writeYAML(t, cfg, manifest)
		writeFile(t, filepath.Join(work, "env", "app.yaml"),
			"TOKEN: op://vault/item/field\n",
		)

		report, code := runValidateJSON(t, nil, cfg)
		if code == 0 || report.Summary.Errors != 1 ||
			!hasFinding(report, "EXTERNAL_PROVIDER_NOT_ENABLED", "TOKEN") {
			t.Errorf("exit %d, report %+v; want one error", code, report)
		}
		writeYAML(t, cfg, manifest+`
			validate: {externalProviderNotEnabled: off}
		`)
		if report, code := runValidateJSON(t, nil, cfg, "--strict"); code != 0 {
			t.Errorf("exit %d with the check off, report %+v", code, report)
		}
		writeYAML(t, cfg, manifest+`
			validate: {externalProviderNotEnabled: warn}
		`)
		if report, code := runValidateJSON(t, nil, cfg); code != 0 ||
			report.Summary.Warnings != 1 {
			t.Errorf("exit %d, report %+v; want one passing warning", code, report)
		}
	})

	t.Run("invalidExternalReference and externalProviderUnavailable", func(t *testing.T) {
		t.Parallel()
		work := t.TempDir()
		cfg := filepath.Join(work, "envx.yaml")
		writeYAML(t, cfg, `
			environments: [production]
			secrets:
			  op: {}
			projects:
			  app:
			    includes: [env/app]
		`)
		writeYAML(t, filepath.Join(work, "env", "app.yaml"), `
			GOOD_REF: ${op://vault/item/field}
			BAD_REF: ${op://incomplete}
		`)

		// Empty PATH ensures the op binary cannot be found.
		env := []string{"PATH=" + t.TempDir()}
		report, code := runValidateJSON(t, env, cfg)
		if code == 0 || !report.Summary.Failed {
			t.Fatalf("expected failure, got exit %d, report %+v", code, report)
		}
		if !hasFinding(report, "INVALID_EXTERNAL_REFERENCE", "BAD_REF") {
			t.Errorf("missing INVALID_EXTERNAL_REFERENCE for BAD_REF; got %+v", report.Findings)
		}
		if !hasFinding(report, "EXTERNAL_PROVIDER_UNAVAILABLE", "op") {
			t.Errorf("missing EXTERNAL_PROVIDER_UNAVAILABLE for op; got %+v", report.Findings)
		}
	})
}

// TestValidatePolicyAndSelection verifies severity overrides, --strict, and
// per-check flag selection end to end.
func TestValidatePolicyAndSelection(t *testing.T) {
	t.Parallel()

	work := t.TempDir()
	cfg := filepath.Join(work, "envx.yaml")
	writeYAML(t, cfg, `
		environments: [development]
		validate:
		  unresolvedVariableReference: warn
		  secretReferenceNotFound: off
		projects:
		  app:
		    includes: [env/app]
	`)
	writeYAML(t, filepath.Join(work, "env", "app.yaml"), `
		MISSING_VAR: "${NOPE}"
		DANGLING: ${secret://app/missing}
	`)

	// Without --strict, a warning-only report exits 0 and off checks are dropped.
	report, code := runValidateJSON(t, nil, cfg)
	if code != 0 || report.Summary.Failed ||
		report.Summary.Warnings != 1 || report.Summary.Errors != 0 {
		t.Fatalf(
			"non-strict report = %+v (exit %d), want 0 errors, 1 warning, pass",
			report, code,
		)
	}
	if !hasFinding(report, "UNRESOLVED_VARIABLE_REFERENCE", "MISSING_VAR") {
		t.Errorf("missing UNRESOLVED_VARIABLE_REFERENCE; got %+v", report.Findings)
	}
	if hasFinding(report, "SECRET_REFERENCE_NOT_FOUND", "") {
		t.Errorf("SECRET_REFERENCE_NOT_FOUND should be suppressed; got %+v", report.Findings)
	}

	// With --strict, the same warning fails with non-zero exit.
	strictReport, strictCode := runValidateJSON(t, nil, cfg, "--strict")
	if strictCode == 0 || !strictReport.Summary.Failed {
		t.Fatalf("strict report = %+v (exit %d), want failure", strictReport, strictCode)
	}

	// Selecting an unrelated check skips UNRESOLVED_VARIABLE_REFERENCE.
	selected, selCode := runValidateJSON(
		t, nil, cfg, "--strict", "--public-key-is-missing",
	)
	if selCode != 0 || selected.Summary.Failed || len(selected.Findings) != 0 {
		t.Fatalf("selected report = %+v (exit %d), want 0 findings", selected, selCode)
	}
}

// TestValidateLocatesFindings verifies validate reports every failure with the
// YAML key and line that declares it, and keeps only the selected checks.
func TestValidateLocatesFindings(t *testing.T) {
	t.Parallel()

	work := t.TempDir()
	cfg := filepath.Join(work, "envx.yaml")
	writeYAML(t, cfg, `
		environments: [development]
		projects:
		  app:
		    includes: [env/app]
	`)
	writeYAML(t, filepath.Join(work, "env", "app.yaml"), `
		base-port: 70000
		api-port:
		  $type: port
		  $default: "${BASE_PORT}"
		review: "${REVIEW_PORT}"
	`)

	all, allCode := runValidateJSON(t, nil, cfg)
	if allCode == 0 || !all.Summary.Failed ||
		all.Summary.Errors != 2 || len(all.Findings) != 2 {
		t.Fatalf("unfiltered report = %+v (exit %d), want 2 errors", all, allCode)
	}

	selected, selCode := runValidateJSON(t, nil, cfg, "--invalid-variable-value")
	if selCode == 0 || !selected.Summary.Failed || len(selected.Findings) != 1 {
		t.Fatalf("selected report = %+v (exit %d), want 1 error", selected, selCode)
	}
	found := selected.Findings[0]
	if found.Code != "INVALID_VARIABLE_VALUE" || found.Key != "API_PORT" ||
		found.YAMLKey != "api-port" || found.Source != "env/app.yaml:4" {
		t.Errorf("finding = %+v, want api-port at env/app.yaml:4", found)
	}
	if strings.Contains(found.Message, "70000") {
		t.Errorf("finding leaked the value: %+v", found)
	}
}

// readFileString reads the file at path as a string and fails t on error.
func readFileString(t *testing.T, path string) string {
	t.Helper()
	//nolint:gosec // test-local path.
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// replaceYAMLKey replaces the first line in doc whose trimmed text starts with
// prefix with replacement, failing t if no line matches.
func replaceYAMLKey(t *testing.T, doc, prefix, replacement string) string {
	t.Helper()
	lines := strings.Split(doc, "\n")
	replaced := false
	for i, line := range lines {
		if strings.HasPrefix(strings.TrimSpace(line), prefix) {
			lines[i] = replacement
			replaced = true
			break
		}
	}
	if !replaced {
		t.Fatalf("key %q not found in:\n%s", prefix, doc)
	}
	return strings.Join(lines, "\n")
}
