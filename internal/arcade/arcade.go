package arcade

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// GameBlueprint describes a declarative Pelican/Calagopus-style game server template.
type GameBlueprint struct {
	ID              string            `yaml:"id" json:"id"`
	Name            string            `yaml:"name" json:"name"`
	Image           string            `yaml:"image" json:"image"`
	DefaultPort     int               `yaml:"default_port" json:"default_port"`
	Protocol        string            `yaml:"protocol" json:"protocol"` // tcp | udp | both
	MinRAMMB        int               `yaml:"min_ram_mb" json:"min_ram_mb"`
	RecommendedRAM  int               `yaml:"recommended_ram_mb" json:"recommended_ram_mb"`
	ModSource       string            `yaml:"mod_source,omitempty" json:"mod_source,omitempty"` // modrinth | curseforge | steam-workshop | none
	Description     string            `yaml:"description" json:"description"`
	EnvDefaults     map[string]string `yaml:"env_defaults,omitempty" json:"env_defaults,omitempty"`
}

type ModResult struct {
	ProjectID   string `json:"project_id"`
	Slug        string `json:"slug"`
	Title       string `json:"title"`
	Description string `json:"description"`
	Downloads   int    `json:"downloads"`
	IconURL     string `json:"icon_url,omitempty"`
}

type ModVersionFile struct {
	VersionID   string `json:"version_id"`
	Filename    string `json:"filename"`
	DownloadURL string `json:"download_url"`
	SHA512      string `json:"sha512,omitempty"`
}

// ModrinthClient searches and resolves exact game-version + loader-matched mods from Modrinth API v2.
type ModrinthClient struct {
	BaseURL    string
	HTTPClient *http.Client
}

func NewModrinthClient() *ModrinthClient {
	return &ModrinthClient{
		BaseURL:    "https://api.modrinth.com/v2",
		HTTPClient: &http.Client{Timeout: 15 * time.Second},
	}
}

func (c *ModrinthClient) SearchMods(ctx context.Context, query, loader, gameVersion string, limit int) ([]ModResult, error) {
	if limit <= 0 || limit > 25 {
		limit = 10
	}
	facets := [][]string{{"project_type:mod"}}
	if loader != "" {
		facets = append(facets, []string{"categories:" + strings.ToLower(loader)})
	}
	if gameVersion != "" {
		facets = append(facets, []string{"versions:" + gameVersion})
	}
	facetsJSON, _ := json.Marshal(facets)
	q := url.Values{
		"query":  {query},
		"limit":  {fmt.Sprintf("%d", limit)},
		"facets": {string(facetsJSON)},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(c.BaseURL, "/")+"/search?"+q.Encode(), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "SolarOS-Arcade/0.2 (+https://github.com/solarr-hub/solar-os)")
	resp, err := c.client().Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return nil, fmt.Errorf("modrinth search returned HTTP %d", resp.StatusCode)
	}
	var parsed struct {
		Hits []ModResult `json:"hits"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&parsed); err != nil {
		return nil, err
	}
	return parsed.Hits, nil
}

func (c *ModrinthClient) ResolveLatestFile(ctx context.Context, projectID, loader, gameVersion string) (ModVersionFile, error) {
	q := url.Values{}
	if strings.TrimSpace(loader) != "" {
		loadersJSON, _ := json.Marshal([]string{strings.ToLower(loader)})
		q.Set("loaders", string(loadersJSON))
	}
	if strings.TrimSpace(gameVersion) != "" {
		versionsJSON, _ := json.Marshal([]string{gameVersion})
		q.Set("game_versions", string(versionsJSON))
	}
	endpoint := fmt.Sprintf("%s/project/%s/version?%s", strings.TrimRight(c.BaseURL, "/"), url.PathEscape(projectID), q.Encode())
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return ModVersionFile{}, err
	}
	req.Header.Set("User-Agent", "SolarOS-Arcade/0.2 (+https://github.com/solarr-hub/solar-os)")
	resp, err := c.client().Do(req)
	if err != nil {
		return ModVersionFile{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return ModVersionFile{}, fmt.Errorf("modrinth versions returned HTTP %d", resp.StatusCode)
	}
	var versions []struct {
		ID    string `json:"id"`
		Files []struct {
			URL      string            `json:"url"`
			Filename string            `json:"filename"`
			Primary  bool              `json:"primary"`
			Hashes   map[string]string `json:"hashes"`
		} `json:"files"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&versions); err != nil {
		return ModVersionFile{}, err
	}
	if len(versions) == 0 || len(versions[0].Files) == 0 {
		return ModVersionFile{}, fmt.Errorf("no compatible %s/%s mod build found for %s", loader, gameVersion, projectID)
	}
	chosen := versions[0].Files[0]
	for _, f := range versions[0].Files {
		if f.Primary {
			chosen = f
			break
		}
	}
	return ModVersionFile{
		VersionID:   versions[0].ID,
		Filename:    chosen.Filename,
		DownloadURL: chosen.URL,
		SHA512:      chosen.Hashes["sha512"],
	}, nil
}

func (c *ModrinthClient) client() *http.Client {
	if c.HTTPClient != nil {
		return c.HTTPClient
	}
	return &http.Client{Timeout: 15 * time.Second}
}

// BuiltinGameBlueprints returns SolarOS's HexOS-parity curated game server lineup.
func BuiltinGameBlueprints() []GameBlueprint {
	return []GameBlueprint{
		{ID: "minecraft-java", Name: "Minecraft (Java — Paper/Fabric/Forge/NeoForge)", Image: "itzg/minecraft-server:latest", DefaultPort: 25565, Protocol: "tcp", MinRAMMB: 2048, RecommendedRAM: 6144, ModSource: "modrinth", Description: "Moddable Java Edition with 1-click Modrinth/CurseForge browser & pre-mod ZFS snapshots."},
		{ID: "minecraft-bedrock", Name: "Minecraft (Bedrock)", Image: "itzg/minecraft-bedrock-server:latest", DefaultPort: 19132, Protocol: "udp", MinRAMMB: 1024, RecommendedRAM: 2048, ModSource: "none", Description: "Crossplay Bedrock server for console, mobile, and Windows."},
		{ID: "palworld", Name: "Palworld", Image: "thijsvanloef/palworld-server-docker:latest", DefaultPort: 8211, Protocol: "udp", MinRAMMB: 8192, RecommendedRAM: 16384, ModSource: "none", Description: "Dedicated Palworld multiplayer survival server."},
		{ID: "valheim", Name: "Valheim", Image: "lloesche/valheim-server:latest", DefaultPort: 2456, Protocol: "udp", MinRAMMB: 4096, RecommendedRAM: 6144, ModSource: "none", Description: "Viking survival co-op with crossplay & automatic world backups."},
		{ID: "satisfactory", Name: "Satisfactory", Image: "wolveix/satisfactory-server:latest", DefaultPort: 7777, Protocol: "both", MinRAMMB: 8192, RecommendedRAM: 12288, ModSource: "none", Description: "Factory-building dedicated multiplayer server."},
		{ID: "rust", Name: "Rust", Image: "didstopia/rust-server:latest", DefaultPort: 28015, Protocol: "both", MinRAMMB: 8192, RecommendedRAM: 16384, ModSource: "none", Description: "Dedicated Rust server with scheduled wipe & Oxide/uMod support."},
		{ID: "cs2", Name: "Counter-Strike 2", Image: "joedwards32/cs2:latest", DefaultPort: 27015, Protocol: "both", MinRAMMB: 4096, RecommendedRAM: 8192, ModSource: "steam-workshop", Description: "Dedicated CS2 server with Steam Workshop maps."},
		{ID: "project-zomboid", Name: "Project Zomboid", Image: "renegademaster/zomboid-dedicated-server:latest", DefaultPort: 16261, Protocol: "udp", MinRAMMB: 4096, RecommendedRAM: 8192, ModSource: "steam-workshop", Description: "Zombie survival dedicated server with Steam Workshop mod lists."},
		{ID: "terraria-tmodloader", Name: "Terraria (tModLoader)", Image: "jacobsmile/tmodloader1.4:latest", DefaultPort: 7777, Protocol: "tcp", MinRAMMB: 2048, RecommendedRAM: 4096, ModSource: "steam-workshop", Description: "Modded Terraria dedicated server with Workshop mod sync."},
		{ID: "enshrouded", Name: "Enshrouded", Image: "mornedhels/enshrouded-server:latest", DefaultPort: 15636, Protocol: "udp", MinRAMMB: 8192, RecommendedRAM: 16384, ModSource: "none", Description: "16-player co-op voxel action RPG server."},
		{ID: "factorio", Name: "Factorio", Image: "factoriotools/factorio:stable", DefaultPort: 34197, Protocol: "udp", MinRAMMB: 2048, RecommendedRAM: 4096, ModSource: "none", Description: "Headless Factorio server with automatic save rotation."},
		{ID: "7-days-to-die", Name: "7 Days to Die", Image: "vinanrra/7dtd-server:latest", DefaultPort: 26900, Protocol: "both", MinRAMMB: 6144, RecommendedRAM: 12288, ModSource: "none", Description: "Open-world undead survival server."},
		{ID: "v-rising", Name: "V Rising", Image: "trueosiris/vrising:latest", DefaultPort: 9876, Protocol: "udp", MinRAMMB: 4096, RecommendedRAM: 8192, ModSource: "none", Description: "Vampire survival castle-building multiplayer server."},
		{ID: "sons-of-the-forest", Name: "Sons of the Forest", Image: "jammsen/sons-of-the-forest-dedicated-server:latest", DefaultPort: 8766, Protocol: "udp", MinRAMMB: 6144, RecommendedRAM: 12288, ModSource: "none", Description: "Co-op survival horror dedicated server."},
		{ID: "ark", Name: "ARK: Survival Evolved", Image: "hermsi/ark-server:latest", DefaultPort: 7777, Protocol: "udp", MinRAMMB: 8192, RecommendedRAM: 16384, ModSource: "steam-workshop", Description: "Dedicated dinosaur survival server."},
		{ID: "l4d2", Name: "Left 4 Dead 2", Image: "cm2network/l4d2:latest", DefaultPort: 27015, Protocol: "both", MinRAMMB: 2048, RecommendedRAM: 4096, ModSource: "steam-workshop", Description: "4-player co-op zombie shooter server."},
		{ID: "cod4x", Name: "Call of Duty 4 (CoD4x)", Image: "solaros/cod4x-server:latest", DefaultPort: 28960, Protocol: "udp", MinRAMMB: 1024, RecommendedRAM: 2048, ModSource: "none", Description: "Classic CoD4x multiplayer (drop your owned .iwd & zone files)."},
		{ID: "hytale", Name: "Hytale Dedicated Server", Image: "solaros/hytale-server:latest", DefaultPort: 5520, Protocol: "udp", MinRAMMB: 4096, RecommendedRAM: 8192, ModSource: "none", Description: "Hytale sandbox RPG server template."},
		{ID: "stardew-valley", Name: "Stardew Valley Co-op", Image: "truman/stardew-multiplayer:latest", DefaultPort: 24642, Protocol: "udp", MinRAMMB: 2048, RecommendedRAM: 4096, ModSource: "none", Description: "Always-on co-op farm server."},
		{ID: "subnautica-nitrox", Name: "Subnautica (Nitrox)", Image: "solaros/subnautica-nitrox:latest", DefaultPort: 11000, Protocol: "udp", MinRAMMB: 4096, RecommendedRAM: 6144, ModSource: "none", Description: "Multiplayer Subnautica powered by open-source Nitrox."},
	}
}
