package main

import "testing"

func TestListenAddr(t *testing.T) {
	cases := []struct {
		port, emulator, host, want string
	}{
		{"8080", "", "", ":8080"},
		{"8080", "localhost:9099", "", "127.0.0.1:8080"},
		// 明確指定 KEEL_LISTEN_HOST 時以它為準（例如容器內須聽所有介面，埠對應才有效）。
		{"8080", "host.docker.internal:9099", "0.0.0.0", "0.0.0.0:8080"},
		{"8080", "", "127.0.0.1", "127.0.0.1:8080"},
	}
	for _, c := range cases {
		if got := listenAddr(c.port, c.emulator, c.host); got != c.want {
			t.Errorf("listenAddr(%q, %q, %q) = %q, want %q", c.port, c.emulator, c.host, got, c.want)
		}
	}
}
