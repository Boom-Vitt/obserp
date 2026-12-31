package datafactory

// VisionReady revalidates a planned vision checkpoint's trust grant without loading weights,
// because the cached role plan can outlive a removed grant. The resident MLX server
// (mlx_server.py) reads the images.
func (s *Store) VisionReady(modelDir string) bool {
	_, err := s.validateTrustedMLXModelDir(modelDir)
	return err == nil
}
