package config

import "time"

type SyncAPI struct {
	Matrix *Global `yaml:"-"`

	Database DatabaseOptions `yaml:"database,omitempty"`

	RealIPHeader string `yaml:"real_ip_header"`

	Fulltext    Fulltext    `yaml:"search"`
	SlidingSync SlidingSync `yaml:"sliding_sync"`
}

func (c *SyncAPI) Defaults(opts DefaultOpts) {
	c.Fulltext.Defaults(opts)
	c.SlidingSync.Defaults(opts)
	if opts.Generate {
		if !opts.SingleDatabase {
			c.Database.ConnectionString = "file:syncapi.db"
		}
	}
}

func (c *SyncAPI) Verify(configErrs *ConfigErrors) {
	c.Fulltext.Verify(configErrs)
	c.SlidingSync.Verify(configErrs)
	if c.Matrix.DatabaseOptions.ConnectionString == "" {
		checkNotEmpty(configErrs, "sync_api.database", string(c.Database.ConnectionString))
	}
}

type Fulltext struct {
	Enabled   bool   `yaml:"enabled"`
	IndexPath Path   `yaml:"index_path"`
	InMemory  bool   `yaml:"in_memory"` // only useful in tests
	Language  string `yaml:"language"`  // the language to use when analysing content
}

func (f *Fulltext) Defaults(opts DefaultOpts) {
	f.Enabled = false
	f.IndexPath = "./searchindex"
	f.Language = "en"
}

func (f *Fulltext) Verify(configErrs *ConfigErrors) {
	if !f.Enabled {
		return
	}
	checkNotEmpty(configErrs, "syncapi.search.index_path", string(f.IndexPath))
	checkNotEmpty(configErrs, "syncapi.search.language", f.Language)
}

// SlidingSync holds configuration for MSC4186 Simplified Sliding Sync support.
type SlidingSync struct {
	// Enabled controls whether the sliding sync endpoint is available.
	Enabled bool `yaml:"enabled"`
	// ConnectionTTL is the duration for which an inactive sliding sync connection
	// is retained before its state is discarded.
	ConnectionTTL time.Duration `yaml:"connection_ttl"`
	// MaxConnections is the maximum number of concurrent sliding sync connections
	// permitted across all users.
	MaxConnections int `yaml:"max_connections"`
}

func (s *SlidingSync) Defaults(opts DefaultOpts) {
	s.Enabled = true
	s.ConnectionTTL = 30 * time.Minute
	s.MaxConnections = 1000
}

// Verify performs validation of the SlidingSync configuration.
// No required fields are validated here; the feature degrades gracefully when disabled.
func (s *SlidingSync) Verify(configErrs *ConfigErrors) {}
