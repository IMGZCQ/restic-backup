package main

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

const (
	currentConfigSchema          = 3
	defaultOverdueThresholdHours = 48
)

type repositoryRecord struct {
	ID                        string            `json:"id"`
	Name                      string            `json:"name"`
	Location                  string            `json:"location"`
	Passwordless              bool              `json:"passwordless,omitempty"`
	SFTP                      *sftpRecord       `json:"sftp,omitempty"`
	CreatedAt                 time.Time         `json:"createdAt"`
	LastBackupAt              *time.Time        `json:"lastBackupAt,omitempty"`
	LastBackupConfig          *backupConfig     `json:"lastBackupConfig,omitempty"`
	LastBackupStatus          string            `json:"lastBackupStatus,omitempty"`
	LastBackupError           string            `json:"lastBackupError,omitempty"`
	ConsecutiveBackupFailures int               `json:"consecutiveBackupFailures,omitempty"`
	NotificationState         map[string]string `json:"notificationState,omitempty"`
	LastAction                string            `json:"lastAction,omitempty"`
	LastStatus                string            `json:"lastStatus,omitempty"`
	LastError                 string            `json:"lastError,omitempty"`
	EnvKeys                   []string          `json:"envKeys,omitempty"`
}

type backupConfig struct {
	Paths         []string `json:"paths"`
	Tags          []string `json:"tags,omitempty"`
	Excludes      []string `json:"excludes,omitempty"`
	Host          string   `json:"host,omitempty"`
	OneFileSystem bool     `json:"oneFileSystem,omitempty"`
	ExcludeCaches bool     `json:"excludeCaches,omitempty"`
}

type sftpRecord struct {
	Port             int    `json:"port,omitempty"`
	IdentityFile     string `json:"identityFile,omitempty"`
	AuthMode         string `json:"authMode,omitempty"`
	AcceptNewHostKey bool   `json:"acceptNewHostKey,omitempty"`
}

type sftpView struct {
	Port             int    `json:"port,omitempty"`
	IdentityFile     string `json:"identityFile,omitempty"`
	AuthMode         string `json:"authMode"`
	AcceptNewHostKey bool   `json:"acceptNewHostKey,omitempty"`
	HasPassword      bool   `json:"hasPassword,omitempty"`
}

type repositoryView struct {
	ID                        string        `json:"id"`
	Name                      string        `json:"name"`
	Location                  string        `json:"location"`
	Passwordless              bool          `json:"passwordless,omitempty"`
	SFTP                      *sftpView     `json:"sftp,omitempty"`
	CreatedAt                 time.Time     `json:"createdAt"`
	LastBackupAt              *time.Time    `json:"lastBackupAt,omitempty"`
	LastBackupConfig          *backupConfig `json:"lastBackupConfig,omitempty"`
	LastBackupStatus          string        `json:"lastBackupStatus,omitempty"`
	LastBackupError           string        `json:"lastBackupError,omitempty"`
	ConsecutiveBackupFailures int           `json:"consecutiveBackupFailures,omitempty"`
	LastAction                string        `json:"lastAction,omitempty"`
	LastStatus                string        `json:"lastStatus,omitempty"`
	LastError                 string        `json:"lastError,omitempty"`
	EnvKeys                   []string      `json:"envKeys,omitempty"`
}

type persistedConfig struct {
	Schema                  int                      `json:"schema"`
	DefaultHost             string                   `json:"defaultHost"`
	OverdueThresholdHours   int                      `json:"overdueThresholdHours,omitempty"`
	NotificationPreferences *notificationPreferences `json:"notificationPreferences,omitempty"`
	Repositories            []repositoryRecord       `json:"repositories"`
	Tasks                   []backupTaskRecord       `json:"tasks,omitempty"`
}

type notificationPreferences struct {
	Failures              bool `json:"failures"`
	TaskStarted           bool `json:"taskStarted"`
	TaskSucceeded         bool `json:"taskSucceeded"`
	TaskSkipped           bool `json:"taskSkipped"`
	RepositoryUnreachable bool `json:"repositoryUnreachable"`
	Overdue               bool `json:"overdue"`
	StorageExhausted      bool `json:"storageExhausted"`
}

type settingsView struct {
	DefaultHost             string                   `json:"defaultHost"`
	OverdueThresholdHours   int                      `json:"overdueThresholdHours"`
	WebhookConfigured       bool                     `json:"webhookConfigured"`
	NotificationPreferences *notificationPreferences `json:"notificationPreferences"`
}

type secretStore struct {
	Backends      map[string]map[string]string `json:"backends"`
	SFTPPasswords map[string]string            `json:"sftpPasswords,omitempty"`
	WebhookURL    string                       `json:"webhookUrl,omitempty"`
}

type repository struct {
	repositoryRecord
	PasswordPath string
	BackendEnv   map[string]string
	SSHPassword  string
}

type store struct {
	mu          sync.RWMutex
	dataDir     string
	configPath  string
	secretsPath string
	config      persistedConfig
	secrets     secretStore
}

var allowedBackendEnv = map[string]struct{}{
	"AWS_ACCESS_KEY_ID":              {},
	"AWS_SECRET_ACCESS_KEY":          {},
	"AWS_SESSION_TOKEN":              {},
	"AWS_DEFAULT_REGION":             {},
	"AWS_ENDPOINT":                   {},
	"AWS_PROFILE":                    {},
	"AWS_SHARED_CREDENTIALS_FILE":    {},
	"AZURE_ACCOUNT_NAME":             {},
	"AZURE_ACCOUNT_KEY":              {},
	"AZURE_ENDPOINT_SUFFIX":          {},
	"B2_ACCOUNT_ID":                  {},
	"B2_ACCOUNT_KEY":                 {},
	"GOOGLE_PROJECT_ID":              {},
	"GOOGLE_APPLICATION_CREDENTIALS": {},
	"RESTIC_REST_USERNAME":           {},
	"RESTIC_REST_PASSWORD":           {},
	"RCLONE_BWLIMIT":                 {},
	"RCLONE_CONFIG":                  {},
	"SWIFT_USERNAME":                 {},
	"SWIFT_PASSWORD":                 {},
	"SWIFT_TENANT_ID":                {},
	"SWIFT_TENANT_NAME":              {},
	"SWIFT_REGION_NAME":              {},
	"SWIFT_AUTH_URL":                 {},
	"SWIFT_DOMAIN_NAME":              {},
	"OS_AUTH_URL":                    {},
	"OS_USERNAME":                    {},
	"OS_PASSWORD":                    {},
	"OS_TENANT_ID":                   {},
	"OS_TENANT_NAME":                 {},
	"OS_REGION_NAME":                 {},
	"OS_DOMAIN_NAME":                 {},
	"OS_PROJECT_NAME":                {},
	"ST_AUTH":                        {},
	"ST_USER":                        {},
	"ST_KEY":                         {},
	"SSL_CERT_FILE":                  {},
	"SSL_CERT_DIR":                   {},
}

func openStore(dataDir string) (*store, error) {
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		return nil, err
	}
	if err := os.Chmod(dataDir, 0o700); err != nil {
		return nil, err
	}
	s := &store{
		dataDir:     dataDir,
		configPath:  filepath.Join(dataDir, "config.json"),
		secretsPath: filepath.Join(dataDir, "secrets.json"),
	}
	if err := s.load(); err != nil {
		return nil, err
	}
	return s, nil
}

func (s *store) load() error {
	host, _ := os.Hostname()
	s.config = persistedConfig{
		Schema:                  currentConfigSchema,
		DefaultHost:             strings.TrimSpace(host),
		OverdueThresholdHours:   defaultOverdueThresholdHours,
		NotificationPreferences: defaultNotificationPreferencesPointer(),
		Repositories:            []repositoryRecord{},
		Tasks:                   []backupTaskRecord{},
	}
	s.secrets = secretStore{
		Backends:      map[string]map[string]string{},
		SFTPPasswords: map[string]string{},
	}

	if data, err := os.ReadFile(s.configPath); err == nil {
		if err := json.Unmarshal(data, &s.config); err != nil {
			return fmt.Errorf("parse config.json: %w", err)
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if data, err := os.ReadFile(s.secretsPath); err == nil {
		if err := json.Unmarshal(data, &s.secrets); err != nil {
			return fmt.Errorf("parse secrets.json: %w", err)
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if s.config.Schema < currentConfigSchema {
		s.config.Schema = currentConfigSchema
	}
	if s.config.DefaultHost == "" {
		s.config.DefaultHost = host
	}
	if s.config.OverdueThresholdHours <= 0 {
		s.config.OverdueThresholdHours = defaultOverdueThresholdHours
	}
	if s.config.NotificationPreferences == nil {
		s.config.NotificationPreferences = defaultNotificationPreferencesPointer()
	}
	if s.config.Repositories == nil {
		s.config.Repositories = []repositoryRecord{}
	}
	if s.config.Tasks == nil {
		s.config.Tasks = []backupTaskRecord{}
	}
	if s.secrets.Backends == nil {
		s.secrets.Backends = map[string]map[string]string{}
	}
	if s.secrets.SFTPPasswords == nil {
		s.secrets.SFTPPasswords = map[string]string{}
	}
	for index := range s.config.Repositories {
		record := &s.config.Repositories[index]
		if record.NotificationState == nil {
			record.NotificationState = map[string]string{}
		}
		if record.SFTP == nil {
			continue
		}
		if record.SFTP.Port == 0 {
			record.SFTP.Port = 22
		}
		record.SFTP.AuthMode = normalizeSFTPAuthMode(record.SFTP.AuthMode, record.SFTP.IdentityFile)
		if record.SFTP.AuthMode != "key" {
			record.SFTP.IdentityFile = ""
		}
	}
	return nil
}

func (s *store) saveConfigLocked() error {
	data, err := json.MarshalIndent(s.config, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	return atomicWrite(s.configPath, data, 0o600)
}

func (s *store) saveSecretsLocked() error {
	data, err := json.MarshalIndent(s.secrets, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	return atomicWrite(s.secretsPath, data, 0o600)
}

func (s *store) listRepositories() []repositoryRecord {
	s.mu.RLock()
	defer s.mu.RUnlock()
	result := append([]repositoryRecord(nil), s.config.Repositories...)
	sort.SliceStable(result, func(i, j int) bool {
		return result[i].CreatedAt.After(result[j].CreatedAt)
	})
	return result
}

func (s *store) publicRepositories() []repositoryView {
	records := s.listRepositories()
	result := make([]repositoryView, 0, len(records))
	for _, record := range records {
		s.mu.RLock()
		hasPassword := s.secrets.SFTPPasswords[record.ID] != ""
		s.mu.RUnlock()
		result = append(result, viewForRecord(record, hasPassword))
	}
	return result
}

func viewForRecord(record repositoryRecord, hasSSHPassword bool) repositoryView {
	keys := append([]string(nil), record.EnvKeys...)
	sort.Strings(keys)
	view := repositoryView{
		ID:                        record.ID,
		Name:                      record.Name,
		Location:                  record.Location,
		Passwordless:              record.Passwordless,
		CreatedAt:                 record.CreatedAt,
		LastBackupAt:              record.LastBackupAt,
		LastBackupConfig:          record.LastBackupConfig,
		LastBackupStatus:          record.LastBackupStatus,
		LastBackupError:           record.LastBackupError,
		ConsecutiveBackupFailures: record.ConsecutiveBackupFailures,
		LastAction:                record.LastAction,
		LastStatus:                record.LastStatus,
		LastError:                 record.LastError,
		EnvKeys:                   keys,
	}
	if record.SFTP != nil {
		view.SFTP = &sftpView{
			Port:             effectiveSFTPPort(record.SFTP),
			IdentityFile:     record.SFTP.IdentityFile,
			AuthMode:         normalizeSFTPAuthMode(record.SFTP.AuthMode, record.SFTP.IdentityFile),
			AcceptNewHostKey: record.SFTP.AcceptNewHostKey,
			HasPassword:      hasSSHPassword,
		}
	}
	return view
}

func (s *store) publicRepository(id string) (repositoryView, error) {
	repo, err := s.repository(id)
	if err != nil {
		return repositoryView{}, err
	}
	return viewForRecord(repo.repositoryRecord, repo.SSHPassword != ""), nil
}

func (s *store) repository(id string) (repository, error) {
	if err := validateID(id); err != nil {
		return repository{}, err
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, record := range s.config.Repositories {
		if record.ID != id {
			continue
		}
		env := map[string]string{}
		for key, value := range s.secrets.Backends[id] {
			env[key] = value
		}
		sshPassword := ""
		if record.SFTP != nil && normalizeSFTPAuthMode(record.SFTP.AuthMode, record.SFTP.IdentityFile) == "password" {
			sshPassword = s.secrets.SFTPPasswords[id]
		}
		passwordPath := ""
		if !record.Passwordless {
			passwordPath = filepath.Join(s.dataDir, "passwords", id+".key")
		}
		return repository{
			repositoryRecord: record,
			PasswordPath:     passwordPath,
			BackendEnv:       env,
			SSHPassword:      sshPassword,
		}, nil
	}
	return repository{}, errors.New("repository not found")
}

func (s *store) defaultHost() string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.config.DefaultHost
}

func (s *store) setDefaultHost(value string) error {
	return s.updateSettings(&value, nil, nil)
}

func (s *store) updateSettings(
	defaultHost *string,
	overdueThresholdHours *int,
	notificationPreferences *notificationPreferences,
) error {
	host := ""
	if defaultHost != nil {
		host = strings.TrimSpace(*defaultHost)
		if host == "" || len(host) > 128 || strings.ContainsAny(host, "\x00\r\n") {
			return errors.New("invalid default hostname")
		}
	}
	if overdueThresholdHours != nil &&
		(*overdueThresholdHours < 1 || *overdueThresholdHours > 24*366) {
		return errors.New("overdue threshold must be between 1 and 8784 hours")
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	previousHost := s.config.DefaultHost
	previousThreshold := s.config.OverdueThresholdHours
	previousNotificationPreferences := cloneNotificationPreferences(s.config.NotificationPreferences)
	if defaultHost != nil {
		s.config.DefaultHost = host
	}
	if overdueThresholdHours != nil {
		s.config.OverdueThresholdHours = *overdueThresholdHours
	}
	if notificationPreferences != nil {
		s.config.NotificationPreferences = cloneNotificationPreferences(notificationPreferences)
	}
	if err := s.saveConfigLocked(); err != nil {
		s.config.DefaultHost = previousHost
		s.config.OverdueThresholdHours = previousThreshold
		s.config.NotificationPreferences = previousNotificationPreferences
		return err
	}
	return nil
}

/*
func (s *store) setDefaultHostLegacy(value string) error {
	value = strings.TrimSpace(value)
	if value == "" || len(value) > 128 || strings.ContainsAny(value, "\x00\r\n") {
		return errors.New("invalid default hostname")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.config.DefaultHost = value
	return s.saveConfigLocked()
}
*/

func (s *store) settings() settingsView {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return settingsView{
		DefaultHost:             s.config.DefaultHost,
		OverdueThresholdHours:   s.config.OverdueThresholdHours,
		WebhookConfigured:       strings.TrimSpace(s.secrets.WebhookURL) != "",
		NotificationPreferences: cloneNotificationPreferences(s.config.NotificationPreferences),
	}
}

func defaultNotificationPreferences() notificationPreferences {
	return notificationPreferences{
		Failures:              true,
		TaskStarted:           false,
		TaskSucceeded:         true,
		TaskSkipped:           true,
		RepositoryUnreachable: true,
		Overdue:               true,
		StorageExhausted:      true,
	}
}

func defaultNotificationPreferencesPointer() *notificationPreferences {
	value := defaultNotificationPreferences()
	return &value
}

func cloneNotificationPreferences(value *notificationPreferences) *notificationPreferences {
	if value == nil {
		return nil
	}
	copied := *value
	return &copied
}

func (s *store) notificationPreferences() notificationPreferences {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.config.NotificationPreferences == nil {
		return defaultNotificationPreferences()
	}
	return *s.config.NotificationPreferences
}

func (s *store) setOverdueThresholdHours(value int) error {
	if value < 1 || value > 24*366 {
		return errors.New("overdue threshold must be between 1 and 8784 hours")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	previous := s.config.OverdueThresholdHours
	s.config.OverdueThresholdHours = value
	if err := s.saveConfigLocked(); err != nil {
		s.config.OverdueThresholdHours = previous
		return err
	}
	return nil
}

func (s *store) webhookURL() string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return strings.TrimSpace(s.secrets.WebhookURL)
}

func (s *store) setWebhookURL(value string) error {
	value = strings.TrimSpace(value)
	s.mu.Lock()
	defer s.mu.Unlock()
	previous := s.secrets.WebhookURL
	s.secrets.WebhookURL = value
	if err := s.saveSecretsLocked(); err != nil {
		s.secrets.WebhookURL = previous
		return err
	}
	return nil
}

func (s *store) clearWebhookURL() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	previous := s.secrets.WebhookURL
	s.secrets.WebhookURL = ""
	if err := s.saveSecretsLocked(); err != nil {
		s.secrets.WebhookURL = previous
		return err
	}
	return nil
}

func (s *store) nextScheduledRun(repositoryID string) *time.Time {
	s.mu.RLock()
	defer s.mu.RUnlock()
	var next *time.Time
	for _, task := range s.config.Tasks {
		if task.RepositoryID != repositoryID || !task.Enabled || task.NextRunAt == nil {
			continue
		}
		candidate := task.NextRunAt.UTC()
		if next == nil || candidate.Before(*next) {
			next = &candidate
		}
	}
	return next
}

func (s *store) markNotificationState(repositoryID, event, value string) (repositoryRecord, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for index := range s.config.Repositories {
		record := &s.config.Repositories[index]
		if record.ID != repositoryID {
			continue
		}
		if record.NotificationState == nil {
			record.NotificationState = map[string]string{}
		}
		if record.NotificationState[event] == value {
			return cloneRepositoryRecord(*record), false, nil
		}
		previous := record.NotificationState[event]
		record.NotificationState[event] = value
		if err := s.saveConfigLocked(); err != nil {
			if previous == "" {
				delete(record.NotificationState, event)
			} else {
				record.NotificationState[event] = previous
			}
			return repositoryRecord{}, false, err
		}
		return cloneRepositoryRecord(*record), true, nil
	}
	return repositoryRecord{}, false, errors.New("repository not found")
}

func (s *store) clearNotificationState(repositoryID, event string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for index := range s.config.Repositories {
		record := &s.config.Repositories[index]
		if record.ID != repositoryID {
			continue
		}
		if record.NotificationState == nil {
			return
		}
		delete(record.NotificationState, event)
		_ = s.saveConfigLocked()
		return
	}
}

func cloneRepositoryRecord(record repositoryRecord) repositoryRecord {
	record.NotificationState = cloneStringMap(record.NotificationState)
	if record.LastBackupAt != nil {
		value := record.LastBackupAt.UTC()
		record.LastBackupAt = &value
	}
	return record
}

func cloneStringMap(values map[string]string) map[string]string {
	if values == nil {
		return map[string]string{}
	}
	copied := make(map[string]string, len(values))
	for key, value := range values {
		copied[key] = value
	}
	return copied
}

func (s *store) saveLastBackupConfig(repositoryID string, config backupConfig) error {
	if err := validateID(repositoryID); err != nil {
		return err
	}
	config.Paths = append([]string(nil), config.Paths...)
	config.Tags = append([]string(nil), config.Tags...)
	config.Excludes = append([]string(nil), config.Excludes...)

	s.mu.Lock()
	defer s.mu.Unlock()
	for index := range s.config.Repositories {
		record := &s.config.Repositories[index]
		if record.ID != repositoryID {
			continue
		}
		previous := record.LastBackupConfig
		record.LastBackupConfig = &config
		if err := s.saveConfigLocked(); err != nil {
			record.LastBackupConfig = previous
			return err
		}
		return nil
	}
	return errors.New("repository not found")
}

func (s *store) createRepository(
	name string,
	location string,
	password string,
	passwordless bool,
	backendEnv map[string]string,
	sftp *sftpRecord,
	sshPassword string,
) (repository, error) {
	name = strings.TrimSpace(name)
	location = strings.TrimSpace(location)
	if name == "" || len(name) > 80 || strings.ContainsAny(name, "\x00\r\n") {
		return repository{}, errors.New("repository name is required and must be shorter than 80 characters")
	}
	if err := validateRepositoryLocation(location); err != nil {
		return repository{}, err
	}
	cleanSFTP, err := validateSFTPOptions(location, sftp)
	if err != nil {
		return repository{}, err
	}
	cleanSSHPassword, err := validateSFTPPassword(cleanSFTP, sshPassword, false)
	if err != nil {
		return repository{}, err
	}
	if !passwordless && password == "" {
		return repository{}, errors.New("repository password is required")
	}
	if !passwordless && (len(password) > 4096 || strings.ContainsRune(password, '\x00')) {
		return repository{}, errors.New("repository password is invalid")
	}
	cleanEnv, err := validateBackendEnv(backendEnv)
	if err != nil {
		return repository{}, err
	}

	id, err := randomID(12)
	if err != nil {
		return repository{}, err
	}
	passwordPath := filepath.Join(s.dataDir, "passwords", id+".key")
	if passwordless {
		passwordPath = ""
	} else if err := atomicWrite(passwordPath, []byte(password), 0o600); err != nil {
		return repository{}, fmt.Errorf("write password file: %w", err)
	}
	keys := make([]string, 0, len(cleanEnv))
	for key := range cleanEnv {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	record := repositoryRecord{
		ID:           id,
		Name:         name,
		Location:     location,
		Passwordless: passwordless,
		SFTP:         cleanSFTP,
		CreatedAt:    time.Now().UTC(),
		EnvKeys:      keys,
	}

	s.mu.Lock()
	s.config.Repositories = append(s.config.Repositories, record)
	if len(cleanEnv) > 0 {
		s.secrets.Backends[id] = cleanEnv
	}
	if cleanSSHPassword != "" {
		s.secrets.SFTPPasswords[id] = cleanSSHPassword
	}
	if err := s.saveSecretsLocked(); err != nil {
		s.config.Repositories = s.config.Repositories[:len(s.config.Repositories)-1]
		delete(s.secrets.Backends, id)
		delete(s.secrets.SFTPPasswords, id)
		s.mu.Unlock()
		if passwordPath != "" {
			_ = os.Remove(passwordPath)
		}
		return repository{}, err
	}
	if err := s.saveConfigLocked(); err != nil {
		s.config.Repositories = s.config.Repositories[:len(s.config.Repositories)-1]
		delete(s.secrets.Backends, id)
		delete(s.secrets.SFTPPasswords, id)
		_ = s.saveSecretsLocked()
		s.mu.Unlock()
		if passwordPath != "" {
			_ = os.Remove(passwordPath)
		}
		return repository{}, err
	}
	s.mu.Unlock()

	return repository{
		repositoryRecord: record,
		PasswordPath:     passwordPath,
		BackendEnv:       cleanEnv,
		SSHPassword:      cleanSSHPassword,
	}, nil
}

func (s *store) updateRepository(
	id string,
	name string,
	location string,
	backendEnv map[string]string,
	sftp *sftpRecord,
	sshPassword string,
) (repository, error) {
	if err := validateID(id); err != nil {
		return repository{}, err
	}
	name = strings.TrimSpace(name)
	location = strings.TrimSpace(location)
	if name == "" || len(name) > 80 || strings.ContainsAny(name, "\x00\r\n") {
		return repository{}, errors.New("repository name is required and must be shorter than 80 characters")
	}
	if err := validateRepositoryLocation(location); err != nil {
		return repository{}, err
	}
	cleanSFTP, err := validateSFTPOptions(location, sftp)
	if err != nil {
		return repository{}, err
	}
	cleanEnv, err := validateBackendEnv(backendEnv)
	if err != nil {
		return repository{}, err
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	index := -1
	for candidate := range s.config.Repositories {
		if s.config.Repositories[candidate].ID == id {
			index = candidate
			break
		}
	}
	if index < 0 {
		return repository{}, errors.New("repository not found")
	}

	oldRecord := s.config.Repositories[index]
	if location != oldRecord.Location {
		return repository{}, errors.New("仓库地址创建后不可修改，请创建新仓库或使用新位置")
	}
	oldBackend := s.secrets.Backends[id]
	oldSSHPassword, hadSSHPassword := s.secrets.SFTPPasswords[id]

	passwordValue := sshPassword
	if cleanSFTP != nil && cleanSFTP.AuthMode == "password" && passwordValue == "" {
		if oldSSHPassword == "" {
			return repository{}, errors.New("SSH password is required for password authentication")
		}
		passwordValue = oldSSHPassword
	}
	cleanSSHPassword, err := validateSFTPPassword(cleanSFTP, passwordValue, false)
	if err != nil {
		return repository{}, err
	}

	mergedEnv := map[string]string{}
	for key, value := range oldBackend {
		mergedEnv[key] = value
	}
	for key, value := range cleanEnv {
		mergedEnv[key] = value
	}
	keys := make([]string, 0, len(mergedEnv))
	for key := range mergedEnv {
		keys = append(keys, key)
	}
	sort.Strings(keys)

	updatedRecord := oldRecord
	updatedRecord.Name = name
	updatedRecord.Location = location
	updatedRecord.SFTP = cleanSFTP
	updatedRecord.EnvKeys = keys
	s.config.Repositories[index] = updatedRecord

	if len(mergedEnv) == 0 {
		delete(s.secrets.Backends, id)
	} else {
		s.secrets.Backends[id] = mergedEnv
	}
	if cleanSSHPassword == "" {
		delete(s.secrets.SFTPPasswords, id)
	} else {
		s.secrets.SFTPPasswords[id] = cleanSSHPassword
	}

	if err := s.saveConfigLocked(); err != nil {
		s.config.Repositories[index] = oldRecord
		restoreSecret(s.secrets.Backends, id, oldBackend)
		restoreSecretValue(s.secrets.SFTPPasswords, id, oldSSHPassword, hadSSHPassword)
		return repository{}, err
	}
	if err := s.saveSecretsLocked(); err != nil {
		s.config.Repositories[index] = oldRecord
		restoreSecret(s.secrets.Backends, id, oldBackend)
		restoreSecretValue(s.secrets.SFTPPasswords, id, oldSSHPassword, hadSSHPassword)
		_ = s.saveConfigLocked()
		return repository{}, err
	}

	env := map[string]string{}
	for key, value := range mergedEnv {
		env[key] = value
	}
	passwordPath := ""
	if !updatedRecord.Passwordless {
		passwordPath = filepath.Join(s.dataDir, "passwords", id+".key")
	}
	return repository{
		repositoryRecord: updatedRecord,
		PasswordPath:     passwordPath,
		BackendEnv:       env,
		SSHPassword:      cleanSSHPassword,
	}, nil
}

func restoreSecret(values map[string]map[string]string, id string, previous map[string]string) {
	if len(previous) == 0 {
		delete(values, id)
		return
	}
	copied := map[string]string{}
	for key, value := range previous {
		copied[key] = value
	}
	values[id] = copied
}

func restoreSecretValue(values map[string]string, id, previous string, existed bool) {
	if existed {
		values[id] = previous
	} else {
		delete(values, id)
	}
}

func (s *store) deleteRepository(id string) error {
	if err := validateID(id); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	index := -1
	for i, record := range s.config.Repositories {
		if record.ID == id {
			index = i
			break
		}
	}
	if index < 0 {
		return errors.New("repository not found")
	}
	for _, task := range s.config.Tasks {
		if task.RepositoryID == id {
			return errors.New("repository has backup tasks and cannot be deleted")
		}
	}
	removed := s.config.Repositories[index]
	s.config.Repositories = append(s.config.Repositories[:index], s.config.Repositories[index+1:]...)
	removedTasks := make([]backupTaskRecord, 0)
	for _, task := range s.config.Tasks {
		if task.RepositoryID != id {
			removedTasks = append(removedTasks, task)
		}
	}
	if len(removedTasks) != len(s.config.Tasks) {
		s.config.Tasks = removedTasks
	}
	delete(s.secrets.Backends, id)
	delete(s.secrets.SFTPPasswords, id)
	if err := s.saveConfigLocked(); err != nil {
		s.config.Repositories = append(s.config.Repositories, removed)
		return err
	}
	if err := s.saveSecretsLocked(); err != nil {
		return err
	}
	_ = os.Remove(filepath.Join(s.dataDir, "passwords", id+".key"))
	_ = os.RemoveAll(filepath.Join(s.dataDir, "cache", id))
	return nil
}

func (s *store) recordJobResult(repositoryID string, finishedAt time.Time, action, status, message string, backup bool) repositoryRecord {
	s.mu.Lock()
	defer s.mu.Unlock()
	for index := range s.config.Repositories {
		record := &s.config.Repositories[index]
		if record.ID != repositoryID {
			continue
		}
		record.LastAction = action
		record.LastStatus = status
		record.LastError = message
		if backup {
			switch status {
			case jobSuccess:
				timestamp := finishedAt.UTC()
				record.LastBackupAt = &timestamp
				record.LastBackupStatus = jobSuccess
				record.LastBackupError = ""
				record.ConsecutiveBackupFailures = 0
				record.NotificationState = map[string]string{}
			case jobFailed, jobPartial:
				record.LastBackupStatus = status
				record.LastBackupError = safeJobText(message)
				record.ConsecutiveBackupFailures++
			case jobCancelled:
				// Cancellation is user intent and must not count as a backup failure.
			}
		}
		_ = s.saveConfigLocked()
		return cloneRepositoryRecord(*record)
	}
	return repositoryRecord{}
}

func validateRepositoryLocation(location string) error {
	if location == "" || len(location) > 2048 || strings.ContainsAny(location, "\x00\r\n") {
		return errors.New("repository location is required")
	}
	if filepath.IsAbs(location) {
		return nil
	}
	for _, prefix := range []string{
		"s3:", "rest:", "sftp:", "b2:", "azure:", "gs:", "rclone:", "swift:",
	} {
		if strings.HasPrefix(location, prefix) {
			return nil
		}
	}
	return errors.New("use an absolute local path or a supported restic backend URI")
}

func validateSFTPOptions(location string, input *sftpRecord) (*sftpRecord, error) {
	if input == nil {
		return nil, nil
	}
	if !strings.HasPrefix(location, "sftp:") {
		return nil, errors.New("SFTP connection options require an sftp repository location")
	}
	if input.Port < 1 || input.Port > 65535 {
		return nil, errors.New("SFTP port must be between 1 and 65535")
	}
	authMode := normalizeSFTPAuthMode(input.AuthMode, input.IdentityFile)
	if authMode != "agent" && authMode != "key" && authMode != "password" {
		return nil, errors.New("SFTP authentication mode must be agent, key, or password")
	}
	identityFile := strings.TrimSpace(input.IdentityFile)
	if authMode != "key" {
		identityFile = ""
	}
	if authMode == "key" && identityFile == "" {
		return nil, errors.New("SFTP identity file is required for key authentication")
	}
	if identityFile != "" {
		if len(identityFile) > 2048 || strings.ContainsAny(identityFile, "\x00\r\n'") {
			return nil, errors.New("SFTP identity file path is invalid")
		}
		if !filepath.IsAbs(identityFile) {
			return nil, errors.New("SFTP identity file path must be absolute")
		}
		info, err := os.Stat(identityFile)
		if err != nil || !info.Mode().IsRegular() {
			return nil, errors.New("SFTP identity file is unavailable")
		}
	}
	return &sftpRecord{
		Port:             input.Port,
		IdentityFile:     identityFile,
		AuthMode:         authMode,
		AcceptNewHostKey: input.AcceptNewHostKey,
	}, nil
}

func effectiveSFTPPort(sftp *sftpRecord) int {
	if sftp == nil || sftp.Port == 0 {
		return 22
	}
	return sftp.Port
}

func parseSFTPTarget(location string) (username, host, sftpPath string) {
	value := strings.TrimSpace(location)
	if !strings.HasPrefix(value, "sftp:") {
		return "", "", ""
	}
	value = strings.TrimPrefix(value, "sftp:")
	at := strings.LastIndex(value, "@")
	if at <= 0 || at >= len(value)-1 {
		return "", "", ""
	}
	username = value[:at]
	hostPath := value[at+1:]
	if strings.HasPrefix(hostPath, "[") {
		end := strings.Index(hostPath, "]:")
		if end < 0 {
			return "", "", ""
		}
		return username, hostPath[:end+1], hostPath[end+2:]
	}
	colon := strings.IndexByte(hostPath, ':')
	if colon <= 0 || colon >= len(hostPath)-1 {
		return "", "", ""
	}
	return username, hostPath[:colon], hostPath[colon+1:]
}

func normalizeSFTPAuthMode(authMode, identityFile string) string {
	switch strings.ToLower(strings.TrimSpace(authMode)) {
	case "password":
		return "password"
	case "key":
		return "key"
	case "agent":
		return "agent"
	default:
		if strings.TrimSpace(identityFile) != "" {
			return "key"
		}
		return "agent"
	}
}

func validateSFTPPassword(sftp *sftpRecord, password string, allowEmpty bool) (string, error) {
	if sftp == nil || sftp.AuthMode != "password" {
		return "", nil
	}
	if password == "" {
		if allowEmpty {
			return "", nil
		}
		return "", errors.New("SSH password is required for password authentication")
	}
	if len(password) > 4096 || strings.ContainsAny(password, "\x00\r\n") {
		return "", errors.New("SSH password is invalid")
	}
	return password, nil
}

func validateBackendEnv(input map[string]string) (map[string]string, error) {
	result := map[string]string{}
	for rawKey, value := range input {
		key := strings.TrimSpace(rawKey)
		if key == "" && strings.TrimSpace(value) == "" {
			continue
		}
		if _, ok := allowedBackendEnv[key]; !ok {
			return nil, fmt.Errorf("backend environment variable %q is not allowed", key)
		}
		if len(value) > 4096 || strings.ContainsRune(value, '\x00') {
			return nil, fmt.Errorf("value for %s is invalid", key)
		}
		if value != "" {
			result[key] = value
		}
	}
	return result, nil
}

func randomID(bytes int) (string, error) {
	buffer := make([]byte, bytes)
	if _, err := rand.Read(buffer); err != nil {
		return "", err
	}
	return hex.EncodeToString(buffer), nil
}
