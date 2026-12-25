package systemupdate

import "time"

const (
	DefaultUpdateURL       = "https://updates.walnutcms.com"
	DefaultPublicKey       = "/etc/walnutcms/update-public-key.pem"
	DefaultSocketPath      = "/run/walnutcms/updater.sock"
	DefaultStateDir        = "/var/lib/walnutcms-updater"
	DefaultInstaller       = "/usr/local/lib/walnutcms/install.sh"
	ManifestSchema         = 1
	MaxChannelPointerBytes = 4 << 10
	MaxManifestBytes       = 1 << 20
	MaxAgentRequestBody    = 4 << 10
)

type Phase string

const (
	PhaseIdle          Phase = "idle"
	PhaseChecking      Phase = "checking"
	PhaseAvailable     Phase = "available"
	PhaseDownloading   Phase = "downloading"
	PhaseBackingUp     Phase = "backing_up"
	PhaseInstalling    Phase = "installing"
	PhaseRestarting    Phase = "restarting"
	PhaseComplete      Phase = "complete"
	PhaseFailed        Phase = "failed"
	PhasePlanning      Phase = "planning"
	PhaseStaging       Phase = "staging"
	PhaseFencing       Phase = "fencing"
	PhaseProtected     Phase = "protected"
	PhaseActivating    Phase = "activating"
	PhaseVerifying     Phase = "verifying"
	PhaseRestoreReview Phase = "restore_review"
)

type Status struct {
	RestoreDigest            string     `json:"restore_digest,omitempty"`
	RecoveryCreatedAt        *time.Time `json:"recovery_created_at,omitempty"`
	Supported                bool       `json:"supported"`
	UnsupportedReason        string     `json:"unsupported_reason,omitempty"`
	InstallationMode         string     `json:"installation_mode,omitempty"`
	CurrentVersion           string     `json:"current_version"`
	Action                   string     `json:"action,omitempty"`
	LatestVersion            string     `json:"latest_version,omitempty"`
	UpdateAvailable          bool       `json:"update_available"`
	Phase                    Phase      `json:"phase"`
	JobID                    string     `json:"job_id,omitempty"`
	OperationID              string     `json:"operation_id,omitempty"`
	ProgressURL              string     `json:"progress_url,omitempty"`
	Message                  string     `json:"message,omitempty"`
	Error                    string     `json:"error,omitempty"`
	CheckedAt                *time.Time `json:"checked_at,omitempty"`
	PublishedAt              *time.Time `json:"published_at,omitempty"`
	ReleaseNotesURL          string     `json:"release_notes_url,omitempty"`
	EstimatedDowntimeSeconds int        `json:"estimated_downtime_seconds,omitempty"`
	DatabaseBackupRequired   bool       `json:"database_backup_required"`
	BackupPath               string     `json:"backup_path,omitempty"`
	RecoveryPointPath        string     `json:"recovery_point_path,omitempty"`
	StartedAt                *time.Time `json:"started_at,omitempty"`
	CompletedAt              *time.Time `json:"completed_at,omitempty"`
}

func (s Status) Active() bool {
	switch s.Phase {
	case PhaseDownloading, PhaseBackingUp, PhaseInstalling, PhaseRestarting:
		return true
	case PhasePlanning, PhaseStaging, PhaseFencing, PhaseProtected, PhaseActivating, PhaseVerifying:
		return true
	default:
		return false
	}
}

type RevokedBuild struct {
	Version     string `json:"version"`
	BuildCommit string `json:"build_commit,omitempty"`
	Reason      string `json:"reason"`
}

type Manifest struct {
	ControllerProtocol       int                 `json:"controller_protocol,omitempty"`
	MinimumPostgresMajor     int                 `json:"minimum_postgres_major,omitempty"`
	MaximumPostgresMajor     int                 `json:"maximum_postgres_major,omitempty"`
	RevokedBuilds            []RevokedBuild      `json:"revoked_builds,omitempty"`
	Image                    string              `json:"image,omitempty"`
	SchemaVersion            int                 `json:"schema_version"`
	Channel                  string              `json:"channel"`
	Version                  string              `json:"version"`
	PublishedAt              time.Time           `json:"published_at"`
	ReleaseNotesURL          string              `json:"release_notes_url"`
	ReleaseBaseURL           string              `json:"release_base_url"`
	MinimumSourceVersion     string              `json:"minimum_source_version,omitempty"`
	DatabaseBackupRequired   bool                `json:"database_backup_required"`
	EstimatedDowntimeSeconds int                 `json:"estimated_downtime_seconds,omitempty"`
	Artifacts                map[string]Artifact `json:"artifacts"`
	SignedBody               []byte              `json:"-"`
	SignatureBase64          string              `json:"-"`
}

type ChannelPointer struct {
	Version string `json:"version"`
}

type ReleaseIndex struct {
	Releases []PublishedRelease `json:"releases"`
}

type PublishedRelease struct {
	Version         string    `json:"version"`
	Channel         string    `json:"channel"`
	PublishedAt     time.Time `json:"published_at"`
	ReleaseNotesURL string    `json:"release_notes_url,omitempty"`
}

type ApplyRequest struct {
	ExpectedVersion string `json:"expected_version"`
}

type Artifact struct {
	Filename string `json:"filename"`
	URL      string `json:"url"`
	Size     int64  `json:"size"`
	SHA256   string `json:"sha256"`
}

type agentError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

type agentEnvelope struct {
	Status *Status     `json:"status,omitempty"`
	Error  *agentError `json:"error,omitempty"`
}
