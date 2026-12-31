package seed

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"golang.org/x/crypto/argon2"
	"gopkg.in/yaml.v3"
)

const (
	seedMagic      = "SOLARSEED1"
	saltBytes      = 16
	nonceBytes     = 12
	argonTime      = 3
	argonMemoryKB  = 64 * 1024
	argonThreads   = 4
	aesKeyBytes    = 32
)

var (
	ErrInvalidSeedHeader = errors.New("not a valid encrypted Solar Seed file")
	ErrDecryptFailed     = errors.New("failed to decrypt Solar Seed (wrong passphrase or corrupted file)")
	ErrUnsupportedSchema = errors.New("unsupported Solar Seed schema_version")
)

type Seed struct {
	SchemaVersion int                    `yaml:"schema_version" json:"schema_version"`
	Cluster       ClusterSeed            `yaml:"cluster" json:"cluster"`
	Nodes         []NodeSeed             `yaml:"nodes" json:"nodes"`
	Ingress       IngressSeed            `yaml:"ingress" json:"ingress"`
	Stacks        map[string]StackSeed   `yaml:"stacks" json:"stacks"`
	BuddyBackup   BuddyBackupSeed        `yaml:"buddy_backup" json:"buddy_backup"`
	Secrets       map[string]string      `yaml:"secrets,omitempty" json:"secrets,omitempty"`
}

type ClusterSeed struct {
	Name              string `yaml:"name" json:"name"`
	Timezone          string `yaml:"timezone" json:"timezone"`
	UpdateChannel     string `yaml:"update_channel" json:"update_channel"`
	MaintenanceWindow string `yaml:"maintenance_window" json:"maintenance_window"`
}

type NodeSeed struct {
	Hostname      string       `yaml:"hostname" json:"hostname"`
	Role          string       `yaml:"role" json:"role"`
	HardwareNotes string       `yaml:"hardware_notes,omitempty" json:"hardware_notes,omitempty"`
	Storage       *StorageSeed `yaml:"storage,omitempty" json:"storage,omitempty"`
	Workloads     []string     `yaml:"workloads,omitempty" json:"workloads,omitempty"`
}

type StorageSeed struct {
	RootMount string     `yaml:"root_mount" json:"root_mount"`
	Pools     []PoolSeed `yaml:"pools" json:"pools"`
}

type PoolSeed struct {
	Name           string `yaml:"name" json:"name"`
	Type           string `yaml:"type" json:"type"`
	PoolGUID       string `yaml:"pool_guid,omitempty" json:"pool_guid,omitempty"`
	ImportExisting bool   `yaml:"import_existing" json:"import_existing"`
}

type IngressSeed struct {
	Provider         string   `yaml:"provider" json:"provider"`
	Domain           string   `yaml:"domain" json:"domain"`
	LANSplitDNS      bool     `yaml:"lan_split_dns" json:"lan_split_dns"`
	DefaultPINGate   bool     `yaml:"default_pin_gate" json:"default_pin_gate"`
	AllowedCountries []string `yaml:"allowed_countries,omitempty" json:"allowed_countries,omitempty"`
}

type StackSeed struct {
	Enabled bool              `yaml:"enabled" json:"enabled"`
	Node    string            `yaml:"node" json:"node"`
	VPN     *VPNSeed          `yaml:"vpn,omitempty" json:"vpn,omitempty"`
	Apps    []string          `yaml:"apps,omitempty" json:"apps,omitempty"`
	Expose  map[string]string `yaml:"expose,omitempty" json:"expose,omitempty"`
}

type VPNSeed struct {
	Provider   string `yaml:"provider" json:"provider"`
	KillSwitch bool   `yaml:"kill_switch" json:"kill_switch"`
}

type BuddyBackupSeed struct {
	Enabled       bool     `yaml:"enabled" json:"enabled"`
	Encryption    string   `yaml:"encryption" json:"encryption"`
	BandwidthMode string   `yaml:"bandwidth_mode" json:"bandwidth_mode"`
	RestoreMode   string   `yaml:"restore_mode" json:"restore_mode"`
	Peers         []string `yaml:"peers,omitempty" json:"peers,omitempty"`
}

// LoadYAML reads and validates a plaintext solar-seed.yaml file.
func LoadYAML(path string) (Seed, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return Seed{}, err
	}
	return ParseYAML(raw)
}

// ParseYAML parses and validates raw Solar Seed YAML bytes.
func ParseYAML(raw []byte) (Seed, error) {
	var s Seed
	if err := yaml.Unmarshal(raw, &s); err != nil {
		return Seed{}, err
	}
	if s.SchemaVersion != 1 {
		return Seed{}, fmt.Errorf("%w: %d", ErrUnsupportedSchema, s.SchemaVersion)
	}
	return s, nil
}

// Encrypt serializes a Solar Seed as YAML and encrypts it using Argon2id + AES-256-GCM.
func Encrypt(s Seed, passphrase string) ([]byte, error) {
	if s.SchemaVersion == 0 {
		s.SchemaVersion = 1
	}
	if strings.TrimSpace(passphrase) == "" {
		return nil, errors.New("passphrase must not be empty")
	}
	plaintext, err := yaml.Marshal(s)
	if err != nil {
		return nil, err
	}

	salt := make([]byte, saltBytes)
	if _, err := rand.Read(salt); err != nil {
		return nil, err
	}
	nonce := make([]byte, nonceBytes)
	if _, err := rand.Read(nonce); err != nil {
		return nil, err
	}

	key := argon2.IDKey([]byte(passphrase), salt, argonTime, argonMemoryKB, argonThreads, aesKeyBytes)
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}

	header := make([]byte, 0, len(seedMagic)+saltBytes)
	header = append(header, []byte(seedMagic)...)
	header = append(header, salt...)

	ciphertext := gcm.Seal(nil, nonce, plaintext, header)

	out := make([]byte, 0, len(header)+nonceBytes+len(ciphertext))
	out = append(out, header...)
	out = append(out, nonce...)
	out = append(out, ciphertext...)
	return out, nil
}

// Decrypt authenticates and decrypts an encrypted solar-seed.enc payload.
func Decrypt(blob []byte, passphrase string) (Seed, error) {
	minLen := len(seedMagic) + saltBytes + nonceBytes + 16
	if len(blob) < minLen || !bytes.Equal(blob[:len(seedMagic)], []byte(seedMagic)) {
		return Seed{}, ErrInvalidSeedHeader
	}
	headerEnd := len(seedMagic) + saltBytes
	header := blob[:headerEnd]
	salt := blob[len(seedMagic):headerEnd]
	nonce := blob[headerEnd : headerEnd+nonceBytes]
	ciphertext := blob[headerEnd+nonceBytes:]

	key := argon2.IDKey([]byte(passphrase), salt, argonTime, argonMemoryKB, argonThreads, aesKeyBytes)
	block, err := aes.NewCipher(key)
	if err != nil {
		return Seed{}, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return Seed{}, err
	}

	plaintext, err := gcm.Open(nil, nonce, ciphertext, header)
	if err != nil {
		return Seed{}, ErrDecryptFailed
	}
	return ParseYAML(plaintext)
}

// FormatEmergencyRecoveryKit generates a clean printable disaster recovery sheet (never includes the raw passphrase).
func FormatEmergencyRecoveryKit(s Seed, generatedAt time.Time) string {
	var b strings.Builder
	b.WriteString("========================================================\n")
	b.WriteString("             SOLAROS EMERGENCY RECOVERY KIT             \n")
	b.WriteString("========================================================\n")
	fmt.Fprintf(&b, "Generated:      %s\n", generatedAt.UTC().Format(time.RFC3339))
	fmt.Fprintf(&b, "Cluster Name:   %s\n", s.Cluster.Name)
	fmt.Fprintf(&b, "Domain:         %s (%s)\n", s.Ingress.Domain, s.Ingress.Provider)
	fmt.Fprintf(&b, "Nodes Recorded: %d\n", len(s.Nodes))
	for _, n := range s.Nodes {
		fmt.Fprintf(&b, "  - %s [%s]\n", n.Hostname, n.Role)
	}
	b.WriteString("\nRECOVERY STEPS:\n")
	b.WriteString("1. Boot replacement hardware from the SolarOS USB ISO.\n")
	b.WriteString("2. Open http://solar.local:7070 and choose 'Restore from Solar Seed'.\n")
	b.WriteString("3. Upload solar-seed.enc and enter your secret Recovery Passphrase.\n")
	b.WriteString("4. Existing ZFS data pools import untouched; Buddy Backup restores non-destructively.\n")
	b.WriteString("========================================================\n")
	return b.String()
}
