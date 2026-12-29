package config

import "time"

type Config struct {
	Server    Server    `yaml:"server"`
	Discovery Discovery `yaml:"discovery"`
	Protocol  Protocol  `yaml:"protocol"`
	Limits    Limits    `yaml:"limits"`
	AntiAbuse AntiAbuse `yaml:"anti_abuse"`
	Storage   Storage   `yaml:"storage"`
	Web       Web       `yaml:"web"`
	Metrics   Metrics   `yaml:"metrics"`
}

type Server struct {
	ListenAddr      string        `yaml:"listen_addr"`
	Port            int           `yaml:"port"`
	EnableTCP       bool          `yaml:"enable_tcp"`
	EnableUTP       bool          `yaml:"enable_utp"`
	MuxUDP          bool          `yaml:"mux_udp"`
	EnableIPv6      bool          `yaml:"enable_ipv6"`
	PublicIP        string        `yaml:"public_ip"`
	PublicPort      int           `yaml:"public_port"`
	PeerIDPrefix    string        `yaml:"peer_id_prefix"`
	ClientName      string        `yaml:"client_name"`
	LogLevel        string        `yaml:"log_level"`
	LogFormat       string        `yaml:"log_format"`
	ShutdownTimeout time.Duration `yaml:"shutdown_timeout"`
}

type Discovery struct {
	DHT     DHT     `yaml:"dht"`
	Tracker Tracker `yaml:"tracker"`
}

type DHT struct {
	Enabled                bool          `yaml:"enabled"`
	Port                   int           `yaml:"port"`
	AnnounceInterval       time.Duration `yaml:"announce_interval"`
	GetPeersInterval       time.Duration `yaml:"get_peers_interval"`
	MaxConcurrentAnnounces int           `yaml:"max_concurrent_announces"`
	BootstrapNodes         []string      `yaml:"bootstrap_nodes"`
}

type Tracker struct {
	Enabled                bool          `yaml:"enabled"`
	Timeout                time.Duration `yaml:"timeout"`
	DefaultInterval        time.Duration `yaml:"default_interval"`
	MinInterval            time.Duration `yaml:"min_interval"`
	MaxConcurrentAnnounces int           `yaml:"max_concurrent_announces"`
	MaxPeersPerResponse    int           `yaml:"max_peers_per_response"`
	FailureBackoff         time.Duration `yaml:"failure_backoff"`
	DefaultTrackers        []string      `yaml:"default_trackers"`
}

type Protocol struct {
	HandshakeTimeout     time.Duration `yaml:"handshake_timeout"`
	ExtHandshakeTimeout  time.Duration `yaml:"ext_handshake_timeout"`
	KeepaliveInterval    time.Duration `yaml:"keepalive_interval"`
	PeerIdleTimeout      time.Duration `yaml:"peer_idle_timeout"`
	MaxMessageSizeBytes  int           `yaml:"max_message_size_bytes"`
	ReadBufferBytes      int           `yaml:"read_buffer_bytes"`
	WriteBufferBytes     int           `yaml:"write_buffer_bytes"`
	DropUnsupportedPeers bool          `yaml:"drop_unsupported_peers"`
	PEX                  PEX           `yaml:"pex"`
	Holepunch            Holepunch     `yaml:"holepunch"`
	Encryption           Encryption    `yaml:"encryption"`
}

type PEX struct {
	Enabled                 bool          `yaml:"enabled"`
	Interval                time.Duration `yaml:"interval"`
	MaxAddedPerMsg          int           `yaml:"max_added_per_msg"`
	MaxDroppedPerMsg        int           `yaml:"max_dropped_per_msg"`
	MaxInboundPerPeerPerMin int           `yaml:"max_inbound_per_peer_per_min"`
}

type Holepunch struct {
	Enabled bool `yaml:"enabled"`
}

type Encryption struct {
	Mode string `yaml:"mode"`
}

type Limits struct {
	MaxConnections               int           `yaml:"max_connections"`
	MaxInboundConnections        int           `yaml:"max_inbound_connections"`
	MaxOutboundConnections       int           `yaml:"max_outbound_connections"`
	MaxSwarms                    int           `yaml:"max_swarms"`
	MaxConcurrentDials           int           `yaml:"max_concurrent_dials"`
	DialTimeout                  time.Duration `yaml:"dial_timeout"`
	DialRatePerSec               int           `yaml:"dial_rate_per_sec"`
	MaxMemoryMB                  int           `yaml:"max_memory_mb"`
	MaxPeersPerSwarm             int           `yaml:"max_peers_per_swarm"`
	MaxPendingCandidatesPerSwarm int           `yaml:"max_pending_candidates_per_swarm"`
	MaxSwarmDuration             time.Duration `yaml:"max_swarm_duration"`
	SwarmIdleTimeout             time.Duration `yaml:"swarm_idle_timeout"`
	SwarmAnnounceCooldown        time.Duration `yaml:"swarm_announce_cooldown"`
	IPRateLimitIPv4Prefix        int           `yaml:"ip_rate_limit_ipv4_prefix"`
	IPRateLimitIPv6Prefix        int           `yaml:"ip_rate_limit_ipv6_prefix"`
	MaxConnectionsPerIP          int           `yaml:"max_connections_per_ip"`
	MaxConnectionsPerIPPerSwarm  int           `yaml:"max_connections_per_ip_per_swarm"`
	MaxSwarmsPerIP               int           `yaml:"max_swarms_per_ip"`
	SwarmCreateCooldown          time.Duration `yaml:"swarm_create_cooldown"`
	NewConnRatePerIPPerMin       int           `yaml:"new_conn_rate_per_ip_per_min"`
	MaxHolepunchPerPeerPerMin    int           `yaml:"max_holepunch_per_peer_per_min"`
	MaxHolepunchPerTargetPerMin  int           `yaml:"max_holepunch_per_target_per_min"`
	MaxHolepunchPerSwarmPerMin   int           `yaml:"max_holepunch_per_swarm_per_min"`
	MaxGlobalHolepunchPerSec     int           `yaml:"max_global_holepunch_per_sec"`
}

type AntiAbuse struct {
	BogonFilter          bool     `yaml:"bogon_filter"`
	AllowPrivateCIDRs    []string `yaml:"allow_private_cidrs"`
	StrictSwarmIsolation bool     `yaml:"strict_swarm_isolation"`
	Score                Score    `yaml:"score"`
	IPWhitelist          []string `yaml:"ip_whitelist"`
	IPBlacklist          []string `yaml:"ip_blacklist"`
	InfoHashMode         string   `yaml:"infohash_mode"`
	InfoHashList         []string `yaml:"infohash_list"`
}

type Score struct {
	BanThreshold       int           `yaml:"ban_threshold"`
	DecayPerMin        int           `yaml:"decay_per_min"`
	InitialBanDuration time.Duration `yaml:"initial_ban_duration"`
	MaxBanDuration     time.Duration `yaml:"max_ban_duration"`
	BackoffMultiplier  float64       `yaml:"backoff_multiplier"`
	Points             Points        `yaml:"points"`
}

type Points struct {
	InvalidHandshake         int `yaml:"invalid_handshake"`
	HandshakeTimeout         int `yaml:"handshake_timeout"`
	UnexpectedPieceOrRequest int `yaml:"unexpected_piece_or_request"`
	BogonTarget              int `yaml:"bogon_target"`
	HolepunchFlood           int `yaml:"holepunch_flood"`
	PEXFlood                 int `yaml:"pex_flood"`
	ReconnectFlood           int `yaml:"reconnect_flood"`
}

type Storage struct {
	Driver              string        `yaml:"driver"`
	SnapshotInterval    time.Duration `yaml:"snapshot_interval"`
	BanSyncInterval     time.Duration `yaml:"ban_sync_interval"`
	EventRetentionHours int           `yaml:"event_retention_hours"`
	SQLite              SQLite        `yaml:"sqlite"`
	Redis               Redis         `yaml:"redis"`
}

type SQLite struct {
	Path          string `yaml:"path"`
	WAL           bool   `yaml:"wal"`
	BusyTimeoutMS int    `yaml:"busy_timeout_ms"`
	MaxOpenConns  int    `yaml:"max_open_conns"`
}

type Redis struct {
	Addr        string        `yaml:"addr"`
	Username    string        `yaml:"username"`
	Password    string        `yaml:"password"`
	DB          int           `yaml:"db"`
	KeyPrefix   string        `yaml:"key_prefix"`
	InstanceID  string        `yaml:"instance_id"`
	DialTimeout time.Duration `yaml:"dial_timeout"`
}

type Web struct {
	Enabled     bool   `yaml:"enabled"`
	ListenAddr  string `yaml:"listen_addr"`
	MaskPeerIPs bool   `yaml:"mask_peer_ips"`
	Auth        Auth   `yaml:"auth"`
}

type Auth struct {
	Mode        string `yaml:"mode"`
	Username    string `yaml:"username"`
	Password    string `yaml:"password"`
	BearerToken string `yaml:"bearer_token"`
}

type Metrics struct {
	IncludePerSwarmLabels bool   `yaml:"include_per_swarm_labels"`
	Enabled               bool   `yaml:"enabled"`
	ListenAddr            string `yaml:"listen_addr"`
	Path                  string `yaml:"path"`
}
