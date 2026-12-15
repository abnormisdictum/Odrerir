package backup

import (
	"errors"
	"fmt"
	"time"

	"go.yaml.in/yaml/v3"

	"github.com/abnormisdictum/odrerir/internal/billing"
	"github.com/abnormisdictum/odrerir/internal/permissions"
	"github.com/abnormisdictum/odrerir/internal/workflow"
)

// Version is the file format version written today.
const Version = 1

// MaxSize caps an uploaded backup file.
const MaxSize = 1 << 20

// File is a settings backup. Each part is optional: a system backup has all
// of them, an organization backup only its own organization.
type File struct {
	Format        string         `yaml:"odrerir_settings"`
	Version       int            `yaml:"version"`
	ExportedAt    time.Time      `yaml:"exported_at"`
	Server        any            `yaml:"server,omitempty"`
	Policy        any            `yaml:"policy,omitempty"`
	Organizations []Organization `yaml:"organizations,omitempty"`
	// Secrets holds the encrypted Secrets, only when a passphrase was given.
	Secrets *Sealed `yaml:"secrets,omitempty"`
}

// Organization is one organization's settings.
type Organization struct {
	Slug       string `yaml:"slug"`
	Name       string `yaml:"name"`
	RequireMFA bool   `yaml:"require_mfa"`
	RequireSSO bool   `yaml:"require_sso"`
	Replicate  bool   `yaml:"replicate"`
	OpenJoin   bool   `yaml:"open_registration,omitempty"`
	SSO        *SSO   `yaml:"sso,omitempty"`
	// Workflow is the upload workflow, if the organization saved one.
	Workflow *workflow.Graph `yaml:"workflow,omitempty"`
	// Permissions says which groups may use which features, if changed
	// from the defaults.
	// Own groups are named "group:<name>" in it.
	Permissions permissions.Grants `yaml:"permissions,omitempty"`
	// Groups are the organization's own groups (not who is in them).
	Groups []Group `yaml:"groups,omitempty"`
	// Billing is the store: currency, platform fee and payment providers.
	// Artists' own provider accounts are not included.
	Billing *billing.Settings `yaml:"billing,omitempty"`
}

// Group is one of an organization's own groups.
type Group struct {
	Name        string `yaml:"name"`
	Description string `yaml:"description,omitempty"`
}

// SSO is an organization's identity provider, without its secret.
type SSO struct {
	Issuer   string `yaml:"issuer"`
	ClientID string `yaml:"client_id"`
	Enabled  bool   `yaml:"enabled"`
}

// Secrets are the secret values left out of the readable part.
type Secrets struct {
	TLSKeyPEM       string            `yaml:"tls_key_pem,omitempty"`
	BackupSecretKey string            `yaml:"backup_secret_key,omitempty"`
	SSOSecrets      map[string]string `yaml:"sso_client_secrets,omitempty"` // by organization slug
}

const formatName = "odrerir settings backup"

// Write encodes f, sealing secrets with pass when pass is not empty.
func Write(f File, secrets Secrets, pass string) ([]byte, error) {
	f.Format, f.Version, f.ExportedAt = formatName, Version, time.Now().UTC().Truncate(time.Second)
	if pass != "" {
		plain, err := yaml.Marshal(secrets)
		if err != nil {
			return nil, err
		}
		if f.Secrets, err = Seal(pass, plain); err != nil {
			return nil, err
		}
	}
	return yaml.Marshal(f)
}

// Read decodes a backup. server and policy are decoded into the given
// values (pointers), when present. Secrets are opened with pass if the
// file has them; without a passphrase they are left empty.
func Read(data []byte, server, policy any, pass string) (*File, *Secrets, error) {
	if len(data) > MaxSize {
		return nil, nil, errors.New("The file is too large to be a settings backup.")
	}
	var raw struct {
		Format        string         `yaml:"odrerir_settings"`
		Version       int            `yaml:"version"`
		ExportedAt    time.Time      `yaml:"exported_at"`
		Server        yaml.Node      `yaml:"server"`
		Policy        yaml.Node      `yaml:"policy"`
		Organizations []Organization `yaml:"organizations"`
		Secrets       *Sealed        `yaml:"secrets"`
	}
	if err := yaml.Unmarshal(data, &raw); err != nil || raw.Format != formatName {
		return nil, nil, errors.New("This is not an Odrerir settings backup.")
	}
	if raw.Version > Version {
		return nil, nil, fmt.Errorf("This backup was made by a newer Odrerir (format %d).", raw.Version)
	}
	f := File{Format: raw.Format, Version: raw.Version, ExportedAt: raw.ExportedAt, Organizations: raw.Organizations, Secrets: raw.Secrets}
	if raw.Server.Kind != 0 && server != nil {
		if err := raw.Server.Decode(server); err != nil {
			return nil, nil, errors.New("The server part of the backup is damaged.")
		}
		f.Server = server
	}
	if raw.Policy.Kind != 0 && policy != nil {
		if err := raw.Policy.Decode(policy); err != nil {
			return nil, nil, errors.New("The policy part of the backup is damaged.")
		}
		f.Policy = policy
	}
	sec := &Secrets{}
	if f.Secrets != nil && pass != "" {
		plain, err := Open(pass, f.Secrets)
		if err != nil {
			return nil, nil, errors.New("The passphrase is wrong, or the file was changed.")
		}
		if err := yaml.Unmarshal(plain, sec); err != nil {
			return nil, nil, errors.New("The secrets in the backup are damaged.")
		}
	}
	return &f, sec, nil
}
