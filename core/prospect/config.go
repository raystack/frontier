package prospect

import "time"

type Config struct {
	// Zero turns the check off.
	RepeatWindow time.Duration `yaml:"repeat_window" mapstructure:"repeat_window" default:"0s"`
}
