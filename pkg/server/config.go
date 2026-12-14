package server

import (
	"time"

	"github.com/raystack/frontier/core/consent"
	"github.com/raystack/frontier/core/deleter"
	"github.com/raystack/frontier/core/metaschema"
	"github.com/raystack/frontier/core/prospect"
	"github.com/raystack/frontier/core/userpat"
	"github.com/raystack/frontier/core/webhook"

	connectinterceptors "github.com/raystack/frontier/pkg/server/connect_interceptors"

	"github.com/raystack/frontier/pkg/mailer"

	"github.com/raystack/frontier/internal/bootstrap"

	"github.com/raystack/frontier/core/authenticate"
)

type WebhooksConfig struct {
	EnableDelete bool `yaml:"enable_delete" mapstructure:"enable_delete" default:"false"`
}

type EntityTerminology struct {
	Singular string `yaml:"singular" mapstructure:"singular" json:"singular"`
	Plural   string `yaml:"plural" mapstructure:"plural" json:"plural"`
}

type TerminologyConfig struct {
	Organization *EntityTerminology `yaml:"organization" mapstructure:"organization" json:"organization,omitempty"`
	Project      *EntityTerminology `yaml:"project" mapstructure:"project" json:"project,omitempty"`
	Team         *EntityTerminology `yaml:"team" mapstructure:"team" json:"team,omitempty"`
	Member       *EntityTerminology `yaml:"member" mapstructure:"member" json:"member,omitempty"`
	User         *EntityTerminology `yaml:"user" mapstructure:"user" json:"user,omitempty"`
	AppName      string             `yaml:"app_name" mapstructure:"app_name" json:"appName,omitempty"`
}

type UIConfig struct {
	Port              int               `yaml:"port" mapstructure:"port"`
	Title             string            `yaml:"title" mapstructure:"title"`
	Logo              string            `yaml:"logo" mapstructure:"logo"`
	AppURL            string            `yaml:"app_url" mapstructure:"app_url"`
	TokenProductId    string            `yaml:"token_product_id" mapstructure:"token_product_id"`
	OrganizationTypes []string          `yaml:"organization_types" mapstructure:"organization_types"`
	Webhooks          WebhooksConfig    `yaml:"webhooks" mapstructure:"webhooks"`
	Terminology       TerminologyConfig `yaml:"terminology" mapstructure:"terminology"`
}

type ConnectConfig struct {
	// port to listen buf connect requests on
	Port int `yaml:"port" mapstructure:"port" default:"8002"`
}

type Config struct {
	// Connect server config
	Connect ConnectConfig `yaml:"connect" mapstructure:"connect"`

	// metrics port
	MetricsPort int `yaml:"metrics_port" mapstructure:"metrics_port" default:"9000"`

	// ShutdownGracePeriod is how long each server waits for in-flight
	// requests to finish during shutdown before cutting them off
	ShutdownGracePeriod time.Duration `yaml:"shutdown_grace_period" mapstructure:"shutdown_grace_period" default:"10s"`

	// ReadHeaderTimeout is how long each server waits for a client to send
	// its request headers before closing the connection
	ReadHeaderTimeout time.Duration `yaml:"read_header_timeout" mapstructure:"read_header_timeout" default:"10s"`

	// IdleTimeout is how long each server keeps an idle keep-alive
	// connection open before closing it. It must be larger than the
	// keep-alive timeout of any fronting proxy, so the proxy never sends
	// a request on a connection the server is already closing
	IdleTimeout time.Duration `yaml:"idle_timeout" mapstructure:"idle_timeout" default:"180s"`

	// Profiler enables /debug/pprof under metrics port
	Profiler bool `yaml:"profiler" mapstructure:"profiler" default:"false"`

	// the network interface to listen on
	Host string `yaml:"host" mapstructure:"host" default:"127.0.0.1"`

	// TODO might not suitable here because it is also being used by proxy
	// Headers which will have user's email id
	IdentityProxyHeader string `yaml:"identity_proxy_header" mapstructure:"identity_proxy_header" default:""`

	Authentication authenticate.Config `yaml:"authentication" mapstructure:"authentication"`

	// Cors configuration setup origin value from where we want to allow cors
	// headers and methods are the list of headers and methods we want to allow
	ConnectCors connectinterceptors.CorsConfig `yaml:"cors" mapstructure:"cors"`

	Admin bootstrap.AdminConfig `yaml:"admin" mapstructure:"admin"`

	Mailer mailer.Config `yaml:"mailer" mapstructure:"mailer"`

	Webhook webhook.Config `yaml:"webhook" mapstructure:"webhook"`
	PAT     userpat.Config `yaml:"pat" mapstructure:"pat"`

	// Consent lists the documents a user must accept at signup. Disabled by default.
	Consent consent.Config `yaml:"consent" mapstructure:"consent"`

	// Deletion says which resources block a project or org delete. Disabled by default.
	Deletion deleter.Config `yaml:"deletion" mapstructure:"deletion"`

	// Prospect sets the repeat window for prospects. Off by default.
	Prospect prospect.Config `yaml:"prospect" mapstructure:"prospect"`

	Metaschema metaschema.Config `yaml:"metaschema" mapstructure:"metaschema"`

	// AdditionalTraitsPath is a file path to a YAML file containing additional preference traits
	// These traits are merged with DefaultTraits at startup
	AdditionalTraitsPath string `yaml:"additional_traits_path" mapstructure:"additional_traits_path"`
}
