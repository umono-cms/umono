package service

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/google/uuid"
	"github.com/umono-cms/umono/internal/repository"
)

type pendingOpErrors struct {
	Confirm  error
	Complete error
	Cancel   error
	Open     error
}

func callPendingOps(svc *MediaService, token string) pendingOpErrors {
	ctx := context.Background()

	_, confirmErr := svc.ConfirmPendingUpload(ctx, token)
	_, completeErr := svc.CompletePreparedUpload(ctx, token)
	cancelErr := svc.CancelPendingUpload(ctx, token)
	reader, _, openErr := svc.OpenPendingUpload(ctx, token)
	if reader != nil {
		reader.Close()
	}

	return pendingOpErrors{
		Confirm:  confirmErr,
		Complete: completeErr,
		Cancel:   cancelErr,
		Open:     openErr,
	}
}

func TestPendingUploadRejectsInvalidToken(t *testing.T) {
	cases := []struct {
		name  string
		token string
	}{
		{name: "parent traversal", token: "../../victim"},
		{name: "single parent traversal", token: "../victim"},
		{name: "empty token", token: ""},
		{name: "non uuid token", token: "not-a-uuid"},
		{name: "uuid with traversal", token: "0193a1b2-c3d4-7e5f-8a9b-0c1d2e3f4a5b/../../../victim"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			db := newMediaVariantTestDB(t)

			root := t.TempDir()
			pendingDir := filepath.Join(root, "uploads", ".pending")
			if err := os.MkdirAll(pendingDir, 0o755); err != nil {
				t.Fatalf("create pending dir: %v", err)
			}
			svc := NewMediaService(repository.NewMediaRepository(db), repository.NewStorageRepository(db), nil, nil, pendingDir)

			victimPath := filepath.Join(root, "victim.json")
			if err := os.WriteFile(victimPath, []byte("{}"), 0o644); err != nil {
				t.Fatalf("write victim file: %v", err)
			}

			notUUIDPath := filepath.Join(pendingDir, "not-a-uuid.json")
			if err := os.WriteFile(notUUIDPath, []byte("{}"), 0o644); err != nil {
				t.Fatalf("write not-a-uuid file: %v", err)
			}

			errs := callPendingOps(svc, tc.token)

			ops := []struct {
				name string
				err  error
			}{
				{name: "ConfirmPendingUpload", err: errs.Confirm},
				{name: "CompletePreparedUpload", err: errs.Complete},
				{name: "CancelPendingUpload", err: errs.Cancel},
				{name: "OpenPendingUpload", err: errs.Open},
			}
			for _, op := range ops {
				if !errors.Is(op.err, ErrPendingUploadMissing) {
					t.Errorf("%s error = %v, want ErrPendingUploadMissing", op.name, op.err)
				}
			}

			for _, path := range []string{victimPath, notUUIDPath} {
				if _, err := os.Stat(path); err != nil {
					t.Errorf("expected %q to still exist, stat error: %v", path, err)
				}
			}
		})
	}
}

func TestPendingUploadWithUUIDTokenIsReadAndDeleted(t *testing.T) {
	db := newMediaVariantTestDB(t)

	root := t.TempDir()
	pendingDir := filepath.Join(root, "uploads", ".pending")
	if err := os.MkdirAll(pendingDir, 0o755); err != nil {
		t.Fatalf("create pending dir: %v", err)
	}
	svc := NewMediaService(repository.NewMediaRepository(db), repository.NewStorageRepository(db), nil, nil, pendingDir)

	token := uuid.NewString()
	pendingPath := filepath.Join(pendingDir, token+".json")
	content := fmt.Sprintf(`{"token":%q,"media":{"storage_id":"missing"}}`, token)
	if err := os.WriteFile(pendingPath, []byte(content), 0o644); err != nil {
		t.Fatalf("write pending upload file: %v", err)
	}

	_, err := svc.ConfirmPendingUpload(context.Background(), token)
	if !errors.Is(err, ErrPendingUploadMissing) {
		t.Fatalf("ConfirmPendingUpload() error = %v, want ErrPendingUploadMissing", err)
	}

	if _, statErr := os.Stat(pendingPath); !os.IsNotExist(statErr) {
		t.Fatalf("expected pending upload file to be deleted, stat error: %v", statErr)
	}
}
