//go:build applecore

package core

func importTVBoxState(file string, synced []byte) error {
	return writeFileAtomic(file, synced)
}
