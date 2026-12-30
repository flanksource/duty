package types

import (
	"errors"
	"strings"
)

// +kubebuilder:object:generate=true
type HTTPBasicAuth struct {
	Authentication `yaml:",inline" json:",inline" template:"true"`
	Digest         bool `yaml:"digest,omitempty" json:"digest,omitempty"`
	// NTLM is no longer supported: an HTTP connection that sets it fails
	NTLM bool `yaml:"ntlm,omitempty" json:"ntlm,omitempty"`
	// NTLMV2 is no longer supported: an HTTP connection that sets it fails
	NTLMV2 bool `yaml:"ntlmv2,omitempty" json:"ntlmv2,omitempty"`
}

// RejectNTLM fails when NTLM is set. Ignoring it would send the username and password as basic auth.
func (auth HTTPBasicAuth) RejectNTLM() error {
	if auth.NTLM || auth.NTLMV2 {
		return errors.New("ntlm and ntlmv2 are no longer supported")
	}
	return nil
}

// +kubebuilder:object:generate=true
type Authentication struct {
	Username EnvVar `yaml:"username,omitempty" json:"username,omitempty" template:"true"`
	Password EnvVar `yaml:"password,omitempty" json:"password,omitempty" template:"true"`
}

func (auth Authentication) IsEmpty() bool {
	return (auth.Username.IsEmpty() && auth.Password.IsEmpty())
}

func (auth Authentication) GetUsername() string {
	return auth.Username.ValueStatic
}

func (auth Authentication) GetPassword() string {
	return auth.Password.ValueStatic
}

func (auth Authentication) GetDomain() string {
	parts := strings.Split(auth.GetUsername(), "@")
	if len(parts) == 2 {
		return parts[1]
	}
	return ""
}
