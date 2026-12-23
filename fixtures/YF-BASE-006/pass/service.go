//go:build ignore

package service

import "crypto/tls"

func NewClient() *tls.Config {
	return &tls.Config{MinVersion: tls.VersionTLS12}
}
