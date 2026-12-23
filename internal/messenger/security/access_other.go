// SPDX-License-Identifier: Unlicense OR MIT

//go:build !linux || android

package security

// diagnose only passes the error on: the user can do nothing about it here.
// Android is among these systems: it lets no app use a TPM.
func diagnose(err error) Access {
	return Access{Kind: AccessFailed, Detail: err.Error()}
}
