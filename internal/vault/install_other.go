//go:build !linux

package vault

func installNew(tmp, path string) error {
	return installFallback(tmp, path)
}
