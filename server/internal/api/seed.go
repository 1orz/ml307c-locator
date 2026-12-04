package api

import (
	"context"

	"github.com/ml307c/locsrv/internal/auth"
	"github.com/ml307c/locsrv/internal/domain"
)

// seedSuperadmin creates the platform super admin on first boot when none exists.
func (s *Server) seedSuperadmin(ctx context.Context) error {
	n, err := s.st.CountSuperadmins(ctx)
	if err != nil {
		return err
	}
	if n > 0 {
		return nil
	}
	if s.cfg.SuperPassword == "" {
		s.log.Warn("no superadmin exists and SUPERADMIN_PASSWORD is empty; skipping seed")
		return nil
	}
	hash, err := auth.HashPassword(s.cfg.SuperPassword)
	if err != nil {
		return err
	}
	if _, err := s.st.CreateUser(ctx, nil, s.cfg.SuperEmail, "Super Admin", hash, domain.RoleSuperadmin); err != nil {
		return err
	}
	s.log.Info("seeded superadmin", "email", s.cfg.SuperEmail)
	return nil
}
