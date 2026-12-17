// Optional hooks so the in-process vector cache can follow the table without
// store importing search. Every method is called after the transaction commits.
package store

// EmbeddingHook hears about embedding writes and hard deletions.
type EmbeddingHook interface {
	EmbeddingChanged(itemID, modelName string, vec []float32)
	EmbeddingsRemoved(itemIDs []string)
}

// SetEmbeddingHook registers the one listener. Nil clears it.
func (s *Store) SetEmbeddingHook(h EmbeddingHook) {
	s.hookMu.Lock()
	defer s.hookMu.Unlock()
	s.hook = h
}

func (s *Store) notifyEmbedding(itemID, modelName string, vec []float32) {
	s.hookMu.RLock()
	h := s.hook
	s.hookMu.RUnlock()
	if h != nil {
		h.EmbeddingChanged(itemID, modelName, vec)
	}
}

func (s *Store) notifyEmbeddingsRemoved(ids []string) {
	s.hookMu.RLock()
	h := s.hook
	s.hookMu.RUnlock()
	if h != nil {
		h.EmbeddingsRemoved(ids)
	}
}
