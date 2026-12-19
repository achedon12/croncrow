//go:build !windows

package agent

import (
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestConfigNomad(t *testing.T) {
	cfg, err := ParseConfig(`server_url: "https://cron.example.com"
nomad:
  enabled: true
  address: https://nomad.service.consul:4646/
  token_file: /etc/croncrow/nomad-token
  region: eu-west
  ca_file: /etc/nomad.d/tls/nomad-agent-ca.pem
  cert_file: /etc/croncrow/nomad-cli.pem
  key_file: /etc/croncrow/nomad-cli-key.pem
  server_name: server.eu-west.nomad
`)
	if err != nil {
		t.Fatal(err)
	}
	want := NomadConfig{Enabled: true, Address: "https://nomad.service.consul:4646", TokenFile: "/etc/croncrow/nomad-token",
		Namespace: "*", Region: "eu-west", CAFile: "/etc/nomad.d/tls/nomad-agent-ca.pem", CertFile: "/etc/croncrow/nomad-cli.pem",
		KeyFile: "/etc/croncrow/nomad-cli-key.pem", ServerName: "server.eu-west.nomad"}
	if !reflect.DeepEqual(cfg.Nomad, want) {
		t.Fatalf("nomad = %+v", cfg.Nomad)
	}
	// Off by default, and not checked while off.
	if cfg, err := ParseConfig("server_url: https://x\nnomad.address: nonsense\n"); err != nil || cfg.Nomad.Enabled {
		t.Fatalf("default: %+v %v", cfg, err)
	}
	// Plain http:// to this machine only, unless insecure.
	for _, ok := range []string{
		"nomad.address: http://127.0.0.1:4646\n",
		"nomad.address: http://localhost:4646\n",
		"nomad.address: http://[::1]:4646\n",
		"nomad.address: http://nomad.lan:4646\nnomad.insecure: true\n",
		"nomad.address: https://10.0.0.5:4646\nnomad.namespace: batch-jobs\n",
	} {
		if _, err := ParseConfig("server_url: https://x\nnomad.enabled: true\n" + ok); err != nil {
			t.Errorf("config %q refused: %v", ok, err)
		}
	}
	for _, bad := range []string{
		"",
		"nomad.address: nomad:4646\n",
		"nomad.address: http://nomad.lan:4646\n",
		"nomad.address: ftp://nomad.lan\n",
		"nomad.address: https://user:pass@nomad.lan:4646\n",
		"nomad.address: https://nomad.lan:4646/v1/jobs\n",
		"nomad.address: https://nomad.lan:4646\nnomad.token_file: token\n",
		"nomad.address: https://nomad.lan:4646\nnomad.ca_file: ca.pem\n",
		"nomad.address: https://nomad.lan:4646\nnomad.cert_file: /c.pem\n",
		"nomad.address: https://nomad.lan:4646\nnomad.namespace: a b\n",
		"nomad.address: https://nomad.lan:4646\nnomad.region: \"eu/west\"\n",
		"nomad.address: https://nomad.lan:4646\nnomad.insecure: perhaps\n",
	} {
		if _, err := ParseConfig("server_url: https://x\nnomad.enabled: true\n" + bad); err == nil {
			t.Errorf("config %q accepted", bad)
		}
	}
}

func TestConfigNomadRoundTrip(t *testing.T) {
	cfg := DefaultConfig()
	cfg.ServerURL, cfg.APIKey = "https://cron.example.com", "ccak_x"
	if strings.Contains(cfg.Marshal(), "nomad") {
		t.Fatal("nomad section written while off")
	}
	cfg.Nomad = NomadConfig{Enabled: true, Address: "http://nomad.lan:4646", TokenFile: "/etc/croncrow/nomad-token",
		Namespace: "batch", Insecure: true}
	path := filepath.Join(t.TempDir(), "agent.yml")
	if err := cfg.Save(path); err != nil {
		t.Fatal(err)
	}
	got, err := LoadConfig(path)
	if err != nil || !reflect.DeepEqual(got, cfg) {
		t.Fatalf("got %+v want %+v (%v)", got, cfg, err)
	}
}
