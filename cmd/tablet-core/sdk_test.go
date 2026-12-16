//go:build sdk

package main

import (
	"net/http/httptest"
	"os"
	"os/exec"
	"testing"
	"time"
)

func TestJavaClient(t *testing.T) {
	s := &registry{admin: secret(32), devices: map[string]*installation{}, now: time.Now}
	server := httptest.NewServer(s.routes())
	defer server.Close()
	cmd := exec.Command("java", "-cp", os.Getenv("SDK_CLASSPATH"), "../../examples/Smoke.java", server.URL)
	cmd.Env = append(os.Environ(), "DEMO_ADMIN="+s.admin)
	data, err := cmd.CombinedOutput()
	t.Log(string(data))
	if err != nil {
		t.Fatal(err)
	}
}
