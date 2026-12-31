package apps

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"
)

// AppManifest defines a Tier 1/2 declarative SolarOS catalog blueprint.
type AppManifest struct {
	SchemaVersion       int               `yaml:"schema_version" json:"schema_version"`
	ID                  string            `yaml:"id" json:"id"`
	Name                string            `yaml:"name" json:"name"`
	Category            string            `yaml:"category" json:"category"`
	Tier                int               `yaml:"tier" json:"tier"`
	Description         string            `yaml:"description" json:"description"`
	Image               string            `yaml:"image,omitempty" json:"image,omitempty"`
	Port                int               `yaml:"port,omitempty" json:"port,omitempty"`
	ContainerPort       int               `yaml:"container_port,omitempty" json:"container_port,omitempty"`
	PreferredNodeRole   string            `yaml:"preferred_node_role,omitempty" json:"preferred_node_role,omitempty"`
	MLOffloadRole       string            `yaml:"ml_offload_role,omitempty" json:"ml_offload_role,omitempty"`
	ExposePublicDefault bool              `yaml:"expose_public_default" json:"expose_public_default"`
	DefaultSubdomain    string            `yaml:"default_subdomain,omitempty" json:"default_subdomain,omitempty"`
	GPUPassthrough      string            `yaml:"gpu_passthrough,omitempty" json:"gpu_passthrough,omitempty"`
	EnvDefaults         map[string]string `yaml:"env_defaults,omitempty" json:"env_defaults,omitempty"`
}

// LoadCatalogDirectory scans catalog/apps/*.yaml and returns sorted validated manifests.
func LoadCatalogDirectory(dir string) ([]AppManifest, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var out []AppManifest
	for _, e := range entries {
		if e.IsDir() || (!strings.HasSuffix(e.Name(), ".yaml") && !strings.HasSuffix(e.Name(), ".yml")) {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			return nil, err
		}
		var m AppManifest
		if err := yaml.Unmarshal(raw, &m); err != nil {
			return nil, fmt.Errorf("parse %s: %w", e.Name(), err)
		}
		if m.ID == "" || m.Name == "" {
			return nil, fmt.Errorf("manifest %s missing id or name", e.Name())
		}
		out = append(out, m)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

// WrapCustomCompose rewrites relative host volume paths inside a pasted Tier 3 docker-compose.yml
// into a dedicated SolarOS ZFS dataset directory (/mnt/solar/appdata/<stackID>/...) so pre-update snapshots work automatically.
func WrapCustomCompose(stackID, appDataRoot string, rawCompose []byte) ([]byte, error) {
	var doc map[string]any
	if err := yaml.Unmarshal(rawCompose, &doc); err != nil {
		return nil, fmt.Errorf("invalid docker-compose yaml: %w", err)
	}
	services, ok := doc["services"].(map[string]any)
	if !ok || len(services) == 0 {
		return nil, fmt.Errorf("compose file must declare at least one service under 'services'")
	}
	baseDir := strings.TrimRight(appDataRoot, "/") + "/" + stackID
	for _, svcRaw := range services {
		svc, ok := svcRaw.(map[string]any)
		if !ok {
			continue
		}
		vols, ok := svc["volumes"].([]any)
		if !ok {
			continue
		}
		for i, vRaw := range vols {
			v, ok := vRaw.(string)
			if !ok {
				continue
			}
			if strings.HasPrefix(v, "./") {
				parts := strings.SplitN(v, ":", 2)
				if len(parts) == 2 {
					rel := strings.TrimPrefix(parts[0], "./")
					vols[i] = baseDir + "/" + rel + ":" + parts[1]
				}
			}
		}
		svc["volumes"] = vols
	}
	return yaml.Marshal(doc)
}
