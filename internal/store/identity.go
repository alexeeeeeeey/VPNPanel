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

func (s *Store) LearnReplicationContact(ctx context.Context, peer ReplicationContact) error {
	_, err := s.DB.ExecContext(ctx, `
INSERT INTO panel_nodes(id,name,url,api_key)
SELECT ?,?,?,?
WHERE ?<>(SELECT uuid FROM node_identity WHERE singleton=1)
  AND NOT EXISTS (SELECT 1 FROM replication_changes
    WHERE kind='panel_nodes' AND owner='' AND record_key=? AND (body IS NULL OR body='null'))
ON CONFLICT(id) DO NOTHING`, peer.ID, peer.Name, peer.URL, peer.Key, peer.ID, peer.ID)
	return err
}
