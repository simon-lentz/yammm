package instance

import "fmt"

// Option configures the Validator.
type Option func(*validatorConfig)

// validatorConfig holds validator configuration.
type validatorConfig struct {
	maxIssuesPerInstance int
}

// defaultConfig returns the default validator configuration.
func defaultConfig() *validatorConfig {
	return &validatorConfig{maxIssuesPerInstance: 100}
}

// WithIssueLimit sets how many failures the error holds for one instance: 100
// by default, 0 for no limit. The most severe are kept and the rest counted,
// and no validation stops early. A negative limit is refused by the call that
// validates.
func WithIssueLimit(limit int) Option {
	return func(c *validatorConfig) {
		c.maxIssuesPerInstance = limit
	}
}

// refuse returns an error naming call and the option whose value is outside its
// domain, or nil.
func (c *validatorConfig) refuse(call string) error {
	if c.maxIssuesPerInstance < 0 {
		return fmt.Errorf("instance.%s: WithIssueLimit(%d): want 0 or more", call, c.maxIssuesPerInstance)
	}
	return nil
}

// applyOptions applies the given options to a config.
func applyOptions(opts []Option) *validatorConfig {
	cfg := defaultConfig()
	for _, opt := range opts {
		opt(cfg)
	}
	return cfg
}
