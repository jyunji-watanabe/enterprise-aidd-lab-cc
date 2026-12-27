package main

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

func TestNewLogger(t *testing.T) {
	var buf bytes.Buffer
	logger, err := newLogger(&buf, "json")
	if err != nil {
		t.Fatal(err)
	}
	logger.Info("request", "status", 200)
	var rec map[string]any
	if err := json.Unmarshal(buf.Bytes(), &rec); err != nil {
		t.Fatalf("not JSON: %v: %s", err, buf.String())
	}
	if rec["msg"] != "request" || rec["level"] != "INFO" || rec["status"] != 200.0 {
		t.Errorf("unexpected record %v", rec)
	}

	buf.Reset()
	if logger, err = newLogger(&buf, "text"); err != nil {
		t.Fatal(err)
	}
	logger.Info("request", "status", 200)
	if !strings.Contains(buf.String(), "msg=request status=200") {
		t.Errorf("unexpected text %q", buf.String())
	}

	if _, err := newLogger(&buf, "xml"); err == nil {
		t.Error("unknown format must be rejected")
	}
}
