package service

import "context"

func (s *Service) PlistOf(opts InstallOptions) ([]byte, error) {
	a, err := s.agent(opts)
	if err != nil {
		return nil, err
	}
	return a.plist()
}

func (s *Service) PlannedPlistOf(ctx context.Context, opts InstallOptions) ([]byte, error) {
	planned, opts, err := s.Planned(ctx, opts)
	if err != nil {
		return nil, err
	}
	return planned.PlistOf(opts)
}

func (s *Service) StateDir() string {
	return s.cfg.StateDir
}

func (s *Service) Getenv(name string) string {
	return s.cfg.Getenv(name)
}

func (s *Service) ProgramOf(opts InstallOptions) ([]string, error) {
	a, err := s.agent(opts)
	return a.Program, err
}

func Differences(want, have []byte) ([]string, error) {
	w, err := parsePlist(want)
	if err != nil {
		return nil, err
	}
	h, err := parsePlist(have)
	if err != nil {
		return nil, err
	}
	return differences(w, h, ""), nil
}
