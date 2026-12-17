package main

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

func TestMCPStoryboardProcess(t *testing.T) {
	t.Setenv("IFYTV_TEST_PROCESS", "child")
	t.Setenv("IFYTV_BASE_URL", "https://fixture.invalid")
	t.Setenv("IFYTV_API_KEY", "")
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	pin := strings.Repeat("a", 64)
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestCLIProcess$", "--", "mcp", "--storyboard",
		"--project", "bc85e1de-b478-49ec-8aa9-5dd3c9de833b", "--authorization-id", pin)
	cmd.Stdin = strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-11-25","capabilities":{},"clientInfo":{"name":"fixture","version":"1"}}}
{"jsonrpc":"2.0","method":"notifications/initialized"}
{"jsonrpc":"2.0","id":2,"method":"tools/list","params":{}}
`)
	data, err := cmd.Output()
	if err != nil || !bytes.Contains(data, []byte(`"name":"storyboard_apply"`)) || bytes.Contains(data, []byte(pin)) ||
		bytes.Contains(data, []byte(`"name":"canvas_list"`)) || bytes.Contains(data, []byte("canvas_inspect")) {
		t.Fatalf("unexpected storyboard process response: %v %s", err, data)
	}
}
