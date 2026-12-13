// SPDX-License-Identifier: Unlicense OR MIT

//go:build !((linux && !android) || freebsd)

package mpris

// Service is the player on the bus; there is none here.
type Service struct{}

// Start fails with ErrUnsupported: there is no session bus here.
func Start(Options, Player) (*Service, error) { return nil, ErrUnsupported }

// Changed does nothing.
func (s *Service) Changed() {}

// Close does nothing.
func (s *Service) Close() {}
