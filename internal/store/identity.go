package store

import "context"

func (s *Store) SetNodeName(ctx context.Context, name string) error {
	_, err := s.DB.ExecContext(ctx, "UPDATE node_identity SET name=? WHERE singleton=1", name)
	return err
}

func (s *Store) SetNodeURL(ctx context.Context, address string) error {
	_, err := s.DB.ExecContext(ctx, "UPDATE node_identity SET url=? WHERE singleton=1 AND url<>?", address, address)
	return err
}
