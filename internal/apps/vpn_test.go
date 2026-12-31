package apps

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
)

func TestParseAndWriteWireGuardConf(t *testing.T) {
	sample := `[Interface]
PrivateKey = AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=
Address = 10.64.12.34/32
DNS = 10.64.0.1

[Peer]
PublicKey = BBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBB=
Endpoint = 198.51.100.42:51820
AllowedIPs = 0.0.0.0/0,::/0
`
	dir := t.TempDir()
	out := filepath.Join(dir, "gluetun", "wg0.conf")

	cfg, err := WriteWireGuardConf(out, sample)
	if err != nil {
		t.Fatalf("WriteWireGuardConf failed: %v", err)
	}
	if cfg.EndpointIP != "198.51.100.42" || cfg.EndpointPort != "51820" {
		t.Fatalf("unexpected endpoint parse: %+v", cfg)
	}
	if red := cfg.Redacted(); red.PrivateKey != "" || red.PublicKey == "" {
		t.Fatalf("Redacted should strip private key only: %+v", red)
	}

	if _, err := ParseWireGuardConf("[Interface]\nAddress=10.0.0.2/32\n"); err == nil {
		t.Fatalf("expected invalid wg0.conf without PrivateKey to fail")
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"public_ip":"203.0.113.9","country":"Switzerland","city":"Zurich"}`))
	}))
	defer srv.Close()

	st := CheckGluetunVPN(context.Background(), srv.URL)
	if !st.Reachable || st.PublicIP != "203.0.113.9" || st.Country != "Switzerland" {
		t.Fatalf("unexpected Gluetun VPN status: %+v", st)
	}

	envPath := filepath.Join(dir, "gluetun", "vpn.env")
	credsCfg, err := WriteProviderCreds(envPath, "pia", "p1234567", "super-secret", "Switzerland")
	if err != nil {
		t.Fatalf("WriteProviderCreds failed: %v", err)
	}
	if credsCfg.GluetunProvider != "private internet access" || credsCfg.Redacted().Password != "" {
		t.Fatalf("unexpected provider creds config: %+v", credsCfg)
	}
	if len(SupportedVPNProviders()) < 6 {
		t.Fatalf("expected curated VPN provider roster")
	}
}
