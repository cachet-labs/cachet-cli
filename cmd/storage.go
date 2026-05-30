package cmd

import (
	"github.com/cachet-labs/cachet-cli/internal/storage"
)

// localRecentDir is the project-local directory where captured failures live.
const localRecentDir = ".cachet/recent"

// newLocalStore returns the project-local failure store.
func newLocalStore() *storage.LocalStore {
	return storage.NewLocalStore(localRecentDir)
}

// newGlobalStore returns the global case store rooted at ~/.cachet/cases.
func newGlobalStore() (*storage.GlobalStore, error) {
	base, err := storage.DefaultBaseDir()
	if err != nil {
		return nil, err
	}
	return storage.NewGlobalStore(base)
}

// newIndex returns the global fingerprint index rooted at ~/.cachet.
func newIndex() (*storage.Index, error) {
	base, err := storage.DefaultBaseDir()
	if err != nil {
		return nil, err
	}
	return storage.NewIndex(base)
}
