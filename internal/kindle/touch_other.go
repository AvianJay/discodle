//go:build !linux

package kindle

// OpenTouch finds no panel off the device.
func OpenTouch() *Touch { return nil }
