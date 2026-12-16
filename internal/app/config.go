package app

import (
	"errors"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/joho/godotenv"
	"voices/internal/storage"
	"voices/internal/updates"
)

type Config struct {
	OIDCAutoLinkIssuer, OIDCAutoLinkClientID string
	Audio                                    storage.AudioConfig
	UpdateURL                                string
	UpdateTelemetry                          bool

	// AllowedOrigins lists explicit additional browser origins; request Host is never trusted.
	AllowedOrigins                                          []string
	DatabaseURL, ListenAddr, PublicBaseURL, WebDir, TempDir string
	SonioxKey, AssemblyAIKey, ElevenLabsKey                 string
	OpenAISTTBaseURL, OpenAISTTKey                          string
	LLMBaseURL, LLMModel, LLMKey                            string
	seedEnv                                                 map[string]string
	RestoreMode                                             bool
	MaxUploadBytes                                          int64
	TranscriptionConcurrency, PrepareConcurrency            int
	HTTPTimeout                                             time.Duration
}

func LoadConfig() (Config, error) {
	values, err := godotenv.Read(".env")
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return Config{}, errors.New("cannot parse .env")
	}
	if values == nil {
		values = map[string]string{}
	}
	for _, entry := range os.Environ() {
		key, value, _ := strings.Cut(entry, "=")
		values[key] = value
	}
	get := func(key, fallback string) string {
		if value := values[key]; value != "" {
			return value
		}
		return fallback
	}
	c := Config{seedEnv: values, ListenAddr: get("LISTEN_ADDR", "127.0.0.1:8080"), WebDir: get("WEB_DIR", "web/dist"), TempDir: values["TEMP_DIR"], RestoreMode: values["RESTORE_MODE"] == "true", MaxUploadBytes: 2 << 30, TranscriptionConcurrency: 2, PrepareConcurrency: 1, HTTPTimeout: 2 * time.Minute}
	c.OIDCAutoLinkIssuer = values["OIDC_AUTO_LINK_ISSUER"]
	c.OIDCAutoLinkClientID = values["OIDC_AUTO_LINK_CLIENT_ID"]
	c.Audio = storage.AudioConfig{Endpoint: values["S3_ENDPOINT"], Bucket: values["S3_BUCKET"], Region: values["S3_REGION"]}
	if v := values["S3_WRITE"]; v != "" && v != "true" && v != "false" {
		return c, errors.New("invalid S3_WRITE")
	}
	if c.Audio.AccessKey, err = configSecret(values, "S3_ACCESS_KEY_ID"); err != nil {
		return c, err
	}
	if c.Audio.SecretKey, err = configSecret(values, "S3_SECRET_ACCESS_KEY"); err != nil {
		return c, err
	}
	if c.Audio != (storage.AudioConfig{}) {
		c.Audio.DisableWrites = values["S3_WRITE"] == "false"
	} else if values["S3_WRITE"] == "true" {
		return c, errors.New("S3_WRITE requires an S3 connection")
	}
	c.DatabaseURL, err = configSecret(values, "DATABASE_URL")

	c.UpdateURL = "https://voices.niceeval.com/"
	if value, exists := values["UPDATE_URL"]; exists {
		c.UpdateURL = value
	}
	c.UpdateTelemetry = true
	if value, exists := values["UPDATE_TELEMETRY"]; exists {
		if value != "true" && value != "false" {
			return c, errors.New("UPDATE_TELEMETRY must be true or false")
		}
		c.UpdateTelemetry = value == "true"
	}
	if !updates.ValidEndpoint(c.UpdateURL) {
		return c, errors.New("UPDATE_URL must be an HTTPS URL without credentials, query or fragment")
	}
	if err != nil {
		return c, err
	}
	if c.DatabaseURL == "" {
		return c, errors.New("DATABASE_URL is required")
	}
	// Business configuration is imported only if the database has no saved row.
	for name, dest := range map[string]*int{"TRANSCRIPTION_CONCURRENCY": &c.TranscriptionConcurrency, "PREPARE_CONCURRENCY": &c.PrepareConcurrency} {
		if v := values[name]; v != "" {
			n, e := strconv.Atoi(v)
			if e != nil || n < 1 || n > 32 {
				return c, errors.New("invalid " + name)
			}
			*dest = n
		}
	}
	if v := values["MAX_UPLOAD_BYTES"]; v != "" {
		n, e := strconv.ParseInt(v, 10, 64)
		if e != nil || n < 1 || n > 2<<30 {
			return c, errors.New("MAX_UPLOAD_BYTES must be between 1 and 2147483648")
		}
		c.MaxUploadBytes = n
	}
	return c, nil
}

// The ElevenLabs CLI writes its key to .env.local. Consult it only during
// first-start import, when neither of the deployment settings supplies a key.
func elevenLabsSeed(values map[string]string) (string, error) {
	if values["ELEVENLABS_API_KEY"] != "" || values["ELEVENLABS_API_KEY_FILE"] != "" {
		return configSecret(values, "ELEVENLABS_API_KEY")
	}
	local, err := godotenv.Read(".env.local")
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", errors.New("cannot parse ElevenLabs configuration in .env.local")
	}
	return local["ELEVENLABS_API_KEY"], nil
}

func configSecret(values map[string]string, key string) (string, error) {
	value := values[key]
	if file := values[key+"_FILE"]; file != "" {
		if value != "" {
			return "", errors.New("configure either " + key + " or " + key + "_FILE")
		}
		data, err := os.ReadFile(file)
		if err != nil {
			return "", errors.New("cannot read " + key + "_FILE")
		}
		value = strings.TrimSpace(string(data))
	}
	return value, nil
}
