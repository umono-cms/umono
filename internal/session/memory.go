package session

import (
	"sync"
	"time"
)

// NewMemoryStore returns a store that keeps the sessions in memory: they end
// with the process. secure sets the Secure attribute of the cookies.
func NewMemoryStore(secure bool) *Store {
	return newStore(&memoryStorage{records: map[string]record{}}, secure)
}

// memoryStorage keeps the records in a map.
type memoryStorage struct {
	mu      sync.Mutex
	records map[string]record
}

func (m *memoryStorage) get(id string) (record, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	r, ok := m.records[id]
	return r, ok, nil
}

func (m *memoryStorage) set(id string, r record) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.records[id] = r
	return nil
}

func (m *memoryStorage) delete(id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.records, id)
	return nil
}

func (m *memoryStorage) deleteExpired(now time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for id, r := range m.records {
		if !now.Before(r.expires) {
			delete(m.records, id)
		}
	}
	return nil
}

func (m *memoryStorage) close() error {
	return nil
}
