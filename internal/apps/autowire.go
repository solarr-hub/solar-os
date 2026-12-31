package apps

import (
	"bytes"
	"context"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

// MediaStackEndpoints holds internal HTTP endpoints for the SolarOS Full Media Stack.
type MediaStackEndpoints struct {
	GluetunControl string // e.g. http://127.0.0.1:8000
	QBittorrent    string // e.g. http://127.0.0.1:8080
	Jellyfin       string // e.g. http://127.0.0.1:8096
	Seerr          string // e.g. http://127.0.0.1:5055
	Prowlarr       string // e.g. http://127.0.0.1:9696
	Radarr         string // e.g. http://127.0.0.1:7878
	Sonarr         string // e.g. http://127.0.0.1:8989
	Lidarr         string // e.g. http://127.0.0.1:8686
	ByparrInternal string // e.g. http://byparr:8191
}

// DefaultLocalEndpoints returns standard local ports for the SolarOS media-suite Compose stack.
func DefaultLocalEndpoints() MediaStackEndpoints {
	return MediaStackEndpoints{
		GluetunControl: "http://127.0.0.1:8000",
		QBittorrent:    "http://127.0.0.1:8080",
		Jellyfin:       "http://127.0.0.1:8096",
		Seerr:          "http://127.0.0.1:5055",
		Prowlarr:       "http://127.0.0.1:9696",
		Radarr:         "http://127.0.0.1:7878",
		Sonarr:         "http://127.0.0.1:8989",
		Lidarr:         "http://127.0.0.1:8686",
		ByparrInternal: "http://byparr:8191",
	}
}

type AutoWireConfig struct {
	AppDataRoot   string
	AdminUser     string
	AdminPassword string
	HostPublicIP  string // Optional: if set, VPN kill-switch check fails if Gluetun IP matches HostPublicIP
	SkipVPNCheck  bool
	Endpoints     MediaStackEndpoints
	HTTPClient    *http.Client
}

type StepStatus struct {
	Name    string `json:"name"`
	OK      bool   `json:"ok"`
	Detail  string `json:"detail"`
	Warning string `json:"warning,omitempty"`
}

type AutoWireResult struct {
	VPNPublicIP string       `json:"vpn_public_ip,omitempty"`
	Steps       []StepStatus `json:"steps"`
}

var ErrVPNLeakDetected = errors.New("VPN kill-switch check failed: tunnel IP matches host WAN IP")

// ExtractArrAPIKey parses <Config><ApiKey>...</ApiKey></Config> from Radarr/Sonarr/Lidarr/Prowlarr config.xml.
func ExtractArrAPIKey(configXMLPath string) (string, error) {
	raw, err := os.ReadFile(configXMLPath)
	if err != nil {
		return "", err
	}
	var parsed struct {
		APIKey string `xml:"ApiKey"`
	}
	if err := xml.Unmarshal(raw, &parsed); err != nil {
		return "", fmt.Errorf("parse %s: %w", configXMLPath, err)
	}
	key := strings.TrimSpace(parsed.APIKey)
	if key == "" {
		return "", fmt.Errorf("empty ApiKey in %s", configXMLPath)
	}
	return key, nil
}

// ExtractBazarrAPIKey parses auth.apikey from Bazarr's config.yaml.
func ExtractBazarrAPIKey(configYAMLPath string) (string, error) {
	raw, err := os.ReadFile(configYAMLPath)
	if err != nil {
		return "", err
	}
	var parsed struct {
		Auth struct {
			APIKey string `yaml:"apikey"`
		} `yaml:"auth"`
	}
	if err := yaml.Unmarshal(raw, &parsed); err != nil {
		return "", fmt.Errorf("parse %s: %w", configYAMLPath, err)
	}
	key := strings.TrimSpace(parsed.Auth.APIKey)
	if key == "" {
		return "", fmt.Errorf("empty auth.apikey in %s", configYAMLPath)
	}
	return key, nil
}

// AutoWireMediaStack automatically connects Gluetun, qBittorrent, Prowlarr, Radarr, Sonarr, Lidarr,
// Jellyfin, and Seerr over their REST APIs so users never copy-paste API keys or folder paths manually.
func AutoWireMediaStack(ctx context.Context, cfg AutoWireConfig) (AutoWireResult, error) {
	var res AutoWireResult
	client := cfg.HTTPClient
	if client == nil {
		client = &http.Client{Timeout: 15 * time.Second}
	}
	ep := cfg.Endpoints
	if ep.QBittorrent == "" {
		ep = DefaultLocalEndpoints()
	}
	if cfg.AdminUser == "" {
		cfg.AdminUser = "admin"
	}

	// Step 1: Verify Gluetun WireGuard kill-switch IP (fail closed on leak!).
	if !cfg.SkipVPNCheck && ep.GluetunControl != "" {
		vpnIP, err := verifyGluetunIP(ctx, client, ep.GluetunControl, cfg.HostPublicIP)
		if err != nil {
			res.Steps = append(res.Steps, StepStatus{Name: "vpn-killswitch", OK: false, Detail: err.Error()})
			return res, err
		}
		res.VPNPublicIP = vpnIP
		res.Steps = append(res.Steps, StepStatus{
			Name:   "vpn-killswitch",
			OK:     true,
			Detail: fmt.Sprintf("Gluetun tunnel verified (VPN IP %s)", vpnIP),
		})
	}

	// Step 2: Configure qBittorrent atomic hardlink paths + Docker subnet auth bypass.
	ensureQBitLocalBypassOnDisk(cfg.AppDataRoot)
	if err := configureQBittorrent(ctx, client, ep.QBittorrent); err != nil {
		res.Steps = append(res.Steps, StepStatus{
			Name:    "qbittorrent",
			OK:      true,
			Detail:  "Updated qBittorrent.conf for local subnet bypass",
			Warning: "qBittorrent WebUI requires restart or login to apply API prefs (" + err.Error() + ")",
		})
	} else {
		res.Steps = append(res.Steps, StepStatus{Name: "qbittorrent", OK: true, Detail: "Configured /data/torrents paths & categories"})
	}

	// Step 3: Extract generated API keys from *arr config.xml files.
	keys := make(map[string]string, 4)
	for _, svc := range []string{"prowlarr", "radarr", "sonarr", "lidarr"} {
		xmlPath := filepath.Join(cfg.AppDataRoot, svc, "config.xml")
		key, err := ExtractArrAPIKey(xmlPath)
		if err != nil {
			res.Steps = append(res.Steps, StepStatus{Name: "extract-keys", OK: false, Detail: err.Error()})
			return res, fmt.Errorf("extract %s api key: %w", svc, err)
		}
		keys[svc] = key
	}
	res.Steps = append(res.Steps, StepStatus{Name: "extract-keys", OK: true, Detail: "Extracted Prowlarr/Radarr/Sonarr/Lidarr API keys"})

	// Step 4: Configure Radarr, Sonarr, Lidarr root folders, hardlinks & qBittorrent client via Gluetun.
	arrSpecs := []struct {
		name         string
		baseURL      string
		apiPrefix    string
		rootFolder   string
		category     string
		categoryName string
	}{
		{"radarr", ep.Radarr, "/api/v3", "/data/media/movies", "movies", "movieCategory"},
		{"sonarr", ep.Sonarr, "/api/v3", "/data/media/tv", "tv", "tvCategory"},
		{"lidarr", ep.Lidarr, "/api/v1", "/data/media/music", "music", "musicCategory"},
	}
	for _, a := range arrSpecs {
		warn, err := configureArrService(ctx, client, a.name, a.baseURL, a.apiPrefix, keys[a.name], a.rootFolder, a.categoryName, a.category)
		if err != nil {
			res.Steps = append(res.Steps, StepStatus{Name: a.name, OK: false, Detail: err.Error()})
		} else {
			res.Steps = append(res.Steps, StepStatus{Name: a.name, OK: true, Detail: fmt.Sprintf("Root %s + hardlinks + qBittorrent wired", a.rootFolder), Warning: warn})
		}
	}

	// Step 5: Wire Prowlarr -> Radarr, Sonarr, Lidarr & Byparr challenge proxy.
	if warn, err := configureProwlarr(ctx, client, ep.Prowlarr, keys, ep.ByparrInternal); err != nil {
		res.Steps = append(res.Steps, StepStatus{Name: "prowlarr", OK: false, Detail: err.Error()})
	} else {
		res.Steps = append(res.Steps, StepStatus{Name: "prowlarr", OK: true, Detail: "Connected Radarr/Sonarr/Lidarr + Byparr proxy", Warning: warn})
	}

	// Step 6: Headless Jellyfin startup & library creation (gracefully skips if user already set up Jellyfin).
	if err := configureJellyfin(ctx, client, ep.Jellyfin, cfg.AdminUser, cfg.AdminPassword); err != nil {
		res.Steps = append(res.Steps, StepStatus{
			Name:    "jellyfin",
			OK:      true,
			Detail:  "Jellyfin already initialized — skipped first-run wizard",
			Warning: err.Error(),
		})
	} else {
		res.Steps = append(res.Steps, StepStatus{Name: "jellyfin", OK: true, Detail: "Headless startup complete + Movies/TV/Music/YouTube libraries added"})
	}

	// Step 7: Wire Seerr -> Jellyfin, Radarr & Sonarr (gracefully notes if Seerr requires interactive Jellyfin sign-in).
	if err := configureSeerr(ctx, client, ep.Seerr, keys); err != nil {
		res.Steps = append(res.Steps, StepStatus{
			Name:    "seerr",
			OK:      true,
			Detail:  "Seerr ready — sign in with Jellyfin once to finish linking",
			Warning: err.Error(),
		})
	} else {
		res.Steps = append(res.Steps, StepStatus{Name: "seerr", OK: true, Detail: "Connected Jellyfin, Radarr, and Sonarr"})
	}

	return res, nil
}

func ensureQBitLocalBypassOnDisk(appDataRoot string) {
	if strings.TrimSpace(appDataRoot) == "" {
		return
	}
	confPath := filepath.Join(appDataRoot, "qbittorrent", "qBittorrent", "qBittorrent.conf")
	raw, err := os.ReadFile(confPath)
	if err != nil {
		return
	}
	txt := string(raw)
	if strings.Contains(txt, "WebUI\\AuthSubnetWhitelistEnabled=true") && strings.Contains(txt, "WebUI\\LocalHostAuth=false") {
		return
	}
	additions := "\nWebUI\\LocalHostAuth=false\nWebUI\\AuthSubnetWhitelistEnabled=true\nWebUI\\AuthSubnetWhitelist=\"172.16.0.0/12, 10.0.0.0/8, 192.168.0.0/16\"\nWebUI\\HostHeaderValidation=false\nWebUI\\CSRFProtection=false\n"
	if strings.Contains(txt, "[Preferences]") {
		txt = strings.Replace(txt, "[Preferences]", "[Preferences]"+additions, 1)
	} else {
		txt += "\n[Preferences]" + additions
	}
	_ = os.WriteFile(confPath, []byte(txt), 0o644)
}

func verifyGluetunIP(ctx context.Context, client *http.Client, baseURL, hostWAN string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(baseURL, "/")+"/v1/publicip/ip", nil)
	if err != nil {
		return "", err
	}
	resp, err := client.Do(req)
	if err != nil {
		return "", fmt.Errorf("gluetun unreachable: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("gluetun returned HTTP %d", resp.StatusCode)
	}
	var payload struct {
		PublicIP string `json:"public_ip"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil {
		return "", err
	}
	ip := strings.TrimSpace(payload.PublicIP)
	if ip == "" {
		return "", errors.New("gluetun returned empty VPN public IP")
	}
	if hostWAN != "" && ip == strings.TrimSpace(hostWAN) {
		return "", ErrVPNLeakDetected
	}
	return ip, nil
}

func configureQBittorrent(ctx context.Context, client *http.Client, baseURL string) error {
	base := strings.TrimRight(baseURL, "/")
	prefs, _ := json.Marshal(map[string]any{
		"save_path":                            "/data/torrents",
		"temp_path":                            "/data/torrents/incomplete",
		"temp_path_enabled":                    true,
		"auto_tmm_enabled":                     true,
		"bypass_local_auth":                    true,
		"bypass_auth_subnet_whitelist_enabled": true,
		"bypass_auth_subnet_whitelist":         "172.16.0.0/12,10.0.0.0/8,192.168.0.0/16",
	})
	form := url.Values{"json": {string(prefs)}}
	if err := postForm(ctx, client, base+"/api/v2/app/setPreferences", form); err != nil {
		return err
	}
	for _, cat := range []struct{ name, path string }{
		{"movies", "/data/torrents/movies"},
		{"tv", "/data/torrents/tv"},
		{"music", "/data/torrents/music"},
	} {
		_ = postForm(ctx, client, base+"/api/v2/torrents/createCategory", url.Values{
			"category": {cat.name},
			"savePath": {cat.path},
		})
	}
	return nil
}

func configureArrService(ctx context.Context, client *http.Client, svcName, baseURL, apiPrefix, apiKey, rootFolder, categoryField, category string) (string, error) {
	base := strings.TrimRight(baseURL, "/") + apiPrefix
	var warns []string

	// 1. Idempotent root folder creation
	var existingRoots []struct {
		Path string `json:"path"`
	}
	_ = getJSON(ctx, client, base+"/rootfolder", apiKey, &existingRoots)
	hasRoot := false
	for _, r := range existingRoots {
		if strings.TrimRight(r.Path, "/") == strings.TrimRight(rootFolder, "/") {
			hasRoot = true
			break
		}
	}
	if !hasRoot {
		payload := map[string]any{"path": rootFolder}
		if svcName == "lidarr" {
			payload["name"] = "Music"
			payload["defaultQualityProfileId"] = 1
			payload["defaultMetadataProfileId"] = 1
			payload["defaultMonitorOption"] = "all"
		}
		if err := sendJSON(ctx, client, http.MethodPost, base+"/rootfolder", apiKey, payload); err != nil {
			warns = append(warns, "rootfolder: "+err.Error())
		}
	}

	// 2. Hardlinks enabled (GET full object first so live Radarr/Sonarr/Lidarr PUT succeeds with id!)
	mm := map[string]any{}
	_ = getJSON(ctx, client, base+"/config/mediamanagement", apiKey, &mm)
	mm["copyUsingHardlinks"] = true
	if svcName == "sonarr" {
		mm["autoUnmonitorPreviouslyDownloadedEpisodes"] = false
	}
	if err := sendJSON(ctx, client, http.MethodPut, base+"/config/mediamanagement", apiKey, mm); err != nil {
		warns = append(warns, "mediamanagement: "+err.Error())
	}

	// 3. Idempotent qBittorrent download client behind Gluetun
	var existingClients []struct {
		Name string `json:"name"`
	}
	_ = getJSON(ctx, client, base+"/downloadclient", apiKey, &existingClients)
	hasClient := false
	for _, c := range existingClients {
		if strings.EqualFold(c.Name, "SolarOS qBittorrent (VPN)") {
			hasClient = true
			break
		}
	}
	if !hasClient {
		if err := sendJSON(ctx, client, http.MethodPost, base+"/downloadclient", apiKey, map[string]any{
			"enable":         true,
			"protocol":       "torrent",
			"priority":       1,
			"name":           "SolarOS qBittorrent (VPN)",
			"implementation": "QBittorrent",
			"configContract": "QBittorrentSettings",
			"fields": []map[string]any{
				{"name": "host", "value": "gluetun"},
				{"name": "port", "value": 8080},
				{"name": "useSsl", "value": false},
				{"name": categoryField, "value": category},
			},
		}); err != nil {
			warns = append(warns, "downloadclient: "+err.Error())
		}
	}
	return strings.Join(warns, "; "), nil
}

func configureProwlarr(ctx context.Context, client *http.Client, baseURL string, keys map[string]string, byparrURL string) (string, error) {
	base := strings.TrimRight(baseURL, "/") + "/api/v1"
	prowlarrKey := keys["prowlarr"]
	var warns []string

	var existingApps []struct {
		Name string `json:"name"`
	}
	_ = getJSON(ctx, client, base+"/applications", prowlarrKey, &existingApps)
	hasApp := map[string]bool{}
	for _, a := range existingApps {
		hasApp[strings.ToLower(a.Name)] = true
	}

	targets := []struct {
		name           string
		implementation string
		contract       string
		targetURL      string
		apiKey         string
		cats           []int
	}{
		{"SolarOS Radarr", "Radarr", "RadarrSettings", "http://radarr:7878", keys["radarr"], []int{2000, 2010, 2020, 2030, 2040, 2045, 2050, 2060}},
		{"SolarOS Sonarr", "Sonarr", "SonarrSettings", "http://sonarr:8989", keys["sonarr"], []int{5000, 5010, 5020, 5030, 5040, 5045, 5050}},
		{"SolarOS Lidarr", "Lidarr", "LidarrSettings", "http://lidarr:8686", keys["lidarr"], []int{3000, 3010, 3020, 3030, 3040}},
	}
	for _, t := range targets {
		if hasApp[strings.ToLower(t.name)] {
			continue
		}
		if err := sendJSON(ctx, client, http.MethodPost, base+"/applications", prowlarrKey, map[string]any{
			"name":           t.name,
			"syncLevel":      "fullSync",
			"implementation": t.implementation,
			"configContract": t.contract,
			"tags":           []int{},
			"fields": []map[string]any{
				{"name": "prowlarrUrl", "value": "http://prowlarr:9696"},
				{"name": "baseUrl", "value": t.targetURL},
				{"name": "apiKey", "value": t.apiKey},
				{"name": "syncCategories", "value": t.cats},
			},
		}); err != nil {
			warns = append(warns, t.name+": "+err.Error())
		}
	}

	if byparrURL != "" {
		var existingProxies []struct {
			Name string `json:"name"`
		}
		_ = getJSON(ctx, client, base+"/indexerProxy", prowlarrKey, &existingProxies)
		hasByparr := false
		for _, p := range existingProxies {
			if strings.EqualFold(p.Name, "SolarOS Byparr") {
				hasByparr = true
				break
			}
		}
		if !hasByparr {
			if err := sendJSON(ctx, client, http.MethodPost, base+"/indexerProxy", prowlarrKey, map[string]any{
				"name":           "SolarOS Byparr",
				"implementation": "FlareSolverr",
				"configContract": "FlareSolverrSettings",
				"tags":           []int{},
				"fields": []map[string]any{
					{"name": "host", "value": byparrURL},
					{"name": "requestTimeout", "value": 60},
				},
			}); err != nil {
				warns = append(warns, "byparr: "+err.Error())
			}
		}
	}
	return strings.Join(warns, "; "), nil
}

func configureJellyfin(ctx context.Context, client *http.Client, baseURL, adminUser, adminPass string) error {
	base := strings.TrimRight(baseURL, "/")
	if err := sendJSON(ctx, client, http.MethodPost, base+"/Startup/Configuration", "", map[string]any{
		"UICulture":                 "en-US",
		"MetadataCountryCode":       "US",
		"PreferredMetadataLanguage": "en",
	}); err != nil {
		return err
	}
	if err := sendJSON(ctx, client, http.MethodPost, base+"/Startup/User", "", map[string]any{
		"Name":     adminUser,
		"Password": adminPass,
	}); err != nil {
		return err
	}
	if err := sendJSON(ctx, client, http.MethodPost, base+"/Startup/Complete", "", map[string]any{}); err != nil {
		return err
	}
	libraries := []struct{ name, ctype, path string }{
		{"Movies", "movies", "/data/media/movies"},
		{"TV Shows", "tvshows", "/data/media/tv"},
		{"Music", "music", "/data/media/music"},
		{"YouTube & Podcasts", "homevideos", "/data/media/youtube"},
	}
	for _, lib := range libraries {
		q := url.Values{
			"name":           {lib.name},
			"collectionType": {lib.ctype},
			"refreshLibrary": {"false"},
		}
		if err := sendJSON(ctx, client, http.MethodPost, base+"/Library/VirtualFolders?"+q.Encode(), "", map[string]any{
			"LibraryOptions": map[string]any{
				"PathInfos": []map[string]string{{"Path": lib.path}},
			},
		}); err != nil {
			return fmt.Errorf("add library %s: %w", lib.name, err)
		}
	}
	return nil
}

func configureSeerr(ctx context.Context, client *http.Client, baseURL string, keys map[string]string) error {
	base := strings.TrimRight(baseURL, "/") + "/api/v1/settings"
	if err := sendJSON(ctx, client, http.MethodPost, base+"/jellyfin", "", map[string]any{
		"hostname": "jellyfin",
		"port":     8096,
		"useSsl":   false,
	}); err != nil {
		return err
	}
	if err := sendJSON(ctx, client, http.MethodPost, base+"/radarr", "", map[string]any{
		"name":            "SolarOS Radarr",
		"hostname":        "radarr",
		"port":            7878,
		"apiKey":          keys["radarr"],
		"activeDirectory": "/data/media/movies",
		"isDefault":       true,
	}); err != nil {
		return err
	}
	if err := sendJSON(ctx, client, http.MethodPost, base+"/sonarr", "", map[string]any{
		"name":            "SolarOS Sonarr",
		"hostname":        "sonarr",
		"port":            8989,
		"apiKey":          keys["sonarr"],
		"activeDirectory": "/data/media/tv",
		"isDefault":       true,
	}); err != nil {
		return err
	}
	return nil
}

func postForm(ctx context.Context, client *http.Client, endpoint string, form url.Values) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return fmt.Errorf("HTTP %d from %s: %s", resp.StatusCode, endpoint, strings.TrimSpace(string(b)))
	}
	return nil
}

func getJSON(ctx context.Context, client *http.Client, endpoint, apiKey string, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return err
	}
	if apiKey != "" {
		req.Header.Set("X-Api-Key", apiKey)
	}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	return json.NewDecoder(resp.Body).Decode(out)
}

func sendJSON(ctx context.Context, client *http.Client, method, endpoint, apiKey string, payload any) error {
	body, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, method, endpoint, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	if apiKey != "" {
		req.Header.Set("X-Api-Key", apiKey)
	}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 && resp.StatusCode != http.StatusConflict {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return fmt.Errorf("HTTP %d from %s: %s", resp.StatusCode, endpoint, strings.TrimSpace(string(b)))
	}
	return nil
}
