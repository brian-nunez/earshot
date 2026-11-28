package main

import (
	"errors"
	"flag"
	"io"
	"strings"
	"testing"
	"time"
)

func env(vars map[string]string) func(string) string {
	return func(k string) string { return vars[k] }
}

func baseEnv() map[string]string {
	return map[string]string{
		"DATABASE_URL":        "postgres://localhost/earshot",
		"EARSHOT_AUTH_TOKENS": " a , ,b ",
		"EARSHOT_BUCKET":      "audio",
	}
}

func TestParseConfig(t *testing.T) {
	vars := baseEnv()
	vars["EARSHOT_S3_PATH_STYLE"] = "true"
	vars["EARSHOT_LISTEN"] = ":9000"
	cfg, err := parseConfig([]string{"-job-lease", "1m", "-s3-endpoint", "http://minio:9000"}, env(vars), io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.listen != ":9000" || !cfg.s3PathStyle || cfg.lease != time.Minute || cfg.s3Endpoint != "http://minio:9000" ||
		strings.Join(cfg.tokens, ",") != "a,b" || cfg.bucket != "audio" || cfg.workerID == "" {
		t.Fatalf("cfg = %+v", cfg)
	}
}

func TestParseConfigErrors(t *testing.T) {
	for name, tc := range map[string]struct {
		args   []string
		mutate func(map[string]string)
	}{
		"no database":     {mutate: func(m map[string]string) { delete(m, "DATABASE_URL") }},
		"no tokens":       {mutate: func(m map[string]string) { m["EARSHOT_AUTH_TOKENS"] = " , " }},
		"no bucket":       {mutate: func(m map[string]string) { delete(m, "EARSHOT_BUCKET") }},
		"half creds":      {mutate: func(m map[string]string) { m["EARSHOT_S3_ACCESS_KEY_ID"] = "id" }},
		"bad path style":  {mutate: func(m map[string]string) { m["EARSHOT_S3_PATH_STYLE"] = "maybe" }},
		"unknown flag":    {args: []string{"-nope"}},
		"extra arguments": {args: []string{"extra"}},
	} {
		vars := baseEnv()
		if tc.mutate != nil {
			tc.mutate(vars)
		}
		if _, err := parseConfig(tc.args, env(vars), io.Discard); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
	if err := run(t.Context(), []string{"-h"}, env(baseEnv()), io.Discard); !errors.Is(err, flag.ErrHelp) {
		t.Fatalf("help: %v", err)
	}
}
