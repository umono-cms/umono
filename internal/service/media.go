package service

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/google/uuid"
	umonoimage "github.com/umono-cms/umono/internal/image"
	"github.com/umono-cms/umono/internal/media"
	"github.com/umono-cms/umono/internal/models"
	"github.com/umono-cms/umono/internal/repository"
)

const DefaultLocalStorageID = "local"

var (
	ErrMediaNotFound                   = errors.New("media not found")
	ErrUnsupportedMediaType            = errors.New("unsupported media type")
	ErrAliasAlreadyExists              = errors.New("alias already exists")
	ErrInvalidAlias                    = errors.New("invalid alias")
	ErrPendingUploadMissing            = errors.New("pending upload not found")
	ErrLocalStorageImageUploadTooLarge = errors.New("local storage image upload too large")
)

const mediaCacheControl = "public, max-age=31536000, immutable"

const (
	JobTypeMediaVariantPlan     = "media.variant.plan"
	JobTypeMediaVariantGenerate = "media.variant.generate"
)

type countingReader struct {
	reader io.Reader
	count  int64
}

func (r *countingReader) Read(p []byte) (int, error) {
	n, err := r.reader.Read(p)
	r.count += int64(n)
	return n, err
}

type localStorageUploadLimitReader struct {
	reader    io.Reader
	remaining int64
}

func (r *localStorageUploadLimitReader) Read(p []byte) (int, error) {
	if r.remaining <= 0 {
		var extra [1]byte
		n, err := r.reader.Read(extra[:])
		if n > 0 {
			return 0, ErrLocalStorageImageUploadTooLarge
		}
		return 0, err
	}

	if int64(len(p)) > r.remaining {
		p = p[:r.remaining]
	}

	n, err := r.reader.Read(p)
	r.remaining -= int64(n)
	return n, err
}

type UploadMediaInput struct {
	StorageID    string
	OriginalName string
	Alias        string
	MimeType     string
	Size         int64
	Reader       io.Reader
}

type PrepareUploadInput struct {
	StorageID    string
	OriginalName string
	Alias        string
	MimeType     string
	Size         int64
	Hash         string
}

type PrepareUploadResult struct {
	Token   string            `json:"token"`
	URL     string            `json:"url"`
	Headers map[string]string `json:"headers"`
}

type UploadMediaResult struct {
	Media     models.Media
	Duplicate *models.Media
	Pending   *PendingUpload
}

type PendingUpload struct {
	Token        string       `json:"token"`
	Media        models.Media `json:"media"`
	DuplicateID  string       `json:"duplicate_id"`
	DuplicateURL string       `json:"duplicate_url"`
}

type MediaService struct {
	repo               *repository.MediaRepository
	storageRepo        *repository.StorageRepository
	optionRepo         *repository.OptionRepository
	secrets            *SecretService
	jobs               JobEnqueuer
	pendingDir         string
	renderInputChanged func(ctx context.Context)
}

func NewMediaService(
	repo *repository.MediaRepository,
	storageRepo *repository.StorageRepository,
	optionRepo *repository.OptionRepository,
	secrets *SecretService,
	pendingDir string,
	jobEnqueuers ...JobEnqueuer,
) *MediaService {
	var jobs JobEnqueuer
	if len(jobEnqueuers) > 0 {
		jobs = jobEnqueuers[0]
	}

	return &MediaService{
		repo:        repo,
		storageRepo: storageRepo,
		optionRepo:  optionRepo,
		secrets:     secrets,
		jobs:        jobs,
		pendingDir:  pendingDir,
	}
}

func (s *MediaService) SetJobEnqueuer(jobs JobEnqueuer) {
	s.jobs = jobs
}

func (s *MediaService) RegisterVariantJobHandlers(jobs *JobService) error {
	if jobs == nil {
		return ErrJobHandlerRequired
	}
	s.SetJobEnqueuer(jobEnqueuer{service: jobs})
	jobs.SetGroup(variantJobMediaID)
	if err := jobs.RegisterHandler(JobTypeMediaVariantPlan, s.HandleVariantPlanJob); err != nil {
		return err
	}
	return jobs.RegisterHandler(JobTypeMediaVariantGenerate, s.HandleVariantGenerateJob)
}

// OnRenderInputChange sets fn to be called after a media record is created,
// changed or deleted, which can change the render of any page.
func (s *MediaService) OnRenderInputChange(fn func(ctx context.Context)) { s.renderInputChanged = fn }

func (s *MediaService) notifyRenderInputChange(ctx context.Context) {
	if s.renderInputChanged != nil {
		s.renderInputChanged(ctx)
	}
}

func (s *MediaService) EnsureDefaultLocalStorage(root string) error {
	cfg := models.JSONMap{"root": root}

	storage := s.storageRepo.GetByID(DefaultLocalStorageID)
	if storage.ID == "" {
		s.storageRepo.Create(models.Storage{
			ID:     DefaultLocalStorageID,
			Name:   "Local Storage",
			Type:   models.StorageTypeLocal,
			Config: cfg,
		})
		return nil
	}

	if storage.Type != models.StorageTypeLocal || fmt.Sprint(storage.Config["root"]) != root {
		storage.Name = "Local Storage"
		storage.Type = models.StorageTypeLocal
		storage.Config = cfg
		s.storageRepo.Update(storage)
	}

	return nil
}

func (s *MediaService) GetAll() []models.Media {
	return s.repo.GetAll()
}

// GetPage returns a page of the media as the admin sidebar lists them and the offset of the next page, or 0 when there is none.
func (s *MediaService) GetPage(offset int) ([]models.Media, int) {
	if offset < 0 {
		offset = 0
	}
	items := s.repo.GetPage(offset, listPageSize+1)
	return pageOf(items, offset)
}

func (s *MediaService) GetByID(id string) (models.Media, error) {
	media := s.repo.GetByID(id)
	if media.ID == "" {
		return models.Media{}, ErrMediaNotFound
	}
	return media, nil
}

func (s *MediaService) GetByIDWithVariants(id string) (models.Media, error) {
	media := s.repo.GetByIDWithVariants(id)
	if media.ID == "" {
		return models.Media{}, ErrMediaNotFound
	}
	return media, nil
}

func (s *MediaService) GetByAliasWithVariants(alias string) (models.Media, error) {
	media := s.repo.GetByAliasWithVariants(alias)
	if media.ID == "" {
		return models.Media{}, ErrMediaNotFound
	}
	return media, nil
}

func (s *MediaService) Upload(ctx context.Context, input UploadMediaInput) (UploadMediaResult, error) {
	alias := media.NormalizeAlias(input.Alias)
	if alias != "" && !media.IsKebabCase(alias) {
		return UploadMediaResult{}, ErrInvalidAlias
	}
	if alias != "" && s.aliasExists(alias, "") {
		return UploadMediaResult{}, ErrAliasAlreadyExists
	}

	ext, ok := media.ExtensionByMimeType(input.MimeType)
	if !ok {
		return UploadMediaResult{}, ErrUnsupportedMediaType
	}

	id, err := uuid.NewV7()
	if err != nil {
		return UploadMediaResult{}, err
	}

	pathKey := mediaPathKey(id.String(), ext)
	storageModel, storageBackend, err := s.storageByID(ctx, input.StorageID)
	if err != nil {
		return UploadMediaResult{}, err
	}

	source := input.Reader
	if storageModel.Type == models.StorageTypeLocal {
		limitBytes := s.localStorageImageUploadLimitBytes()
		if input.Size > limitBytes {
			return UploadMediaResult{}, ErrLocalStorageImageUploadTooLarge
		}
		source = &localStorageUploadLimitReader{
			reader:    source,
			remaining: limitBytes,
		}
	}

	hasher := sha256.New()
	counter := &countingReader{reader: source}
	reader := io.TeeReader(counter, hasher)
	if err := storageBackend.Put(ctx, pathKey, reader, media.ObjectMeta{
		ContentType:  input.MimeType,
		CacheControl: mediaCacheControl,
	}); err != nil {
		if storageModel.Type == models.StorageTypeLocal {
			_ = storageBackend.Delete(ctx, pathKey)
		}
		return UploadMediaResult{}, err
	}

	record := models.Media{
		ID:           id.String(),
		StorageID:    storageModel.ID,
		OriginalName: strings.TrimSpace(input.OriginalName),
		PathKey:      pathKey,
		MimeType:     input.MimeType,
		Size:         counter.count,
		Hash:         hex.EncodeToString(hasher.Sum(nil)),
		Metadata:     buildMediaMetadata(alias),
	}

	if width, height, err := s.readDimensions(ctx, storageBackend, record.PathKey, record.MimeType); err == nil {
		record.Metadata["width"] = width
		record.Metadata["height"] = height
	}

	existing := s.repo.GetByHash(record.Hash)
	if existing.ID != "" {
		pending, err := s.savePendingUpload(record, existing.ID)
		if err != nil {
			_ = storageBackend.Delete(ctx, record.PathKey)
			return UploadMediaResult{}, err
		}

		existingURL, _ := s.DirectURL(ctx, existing)
		pending.DuplicateURL = existingURL

		return UploadMediaResult{
			Duplicate: &existing,
			Pending:   pending,
		}, nil
	}

	record = s.repo.Create(record)
	s.notifyRenderInputChange(ctx)
	_ = s.EnqueueVariantPlan(ctx, record.ID)
	return UploadMediaResult{Media: record}, nil
}

func (s *MediaService) PrepareUpload(ctx context.Context, input PrepareUploadInput) (PrepareUploadResult, error) {
	alias := media.NormalizeAlias(input.Alias)
	if alias != "" && !media.IsKebabCase(alias) {
		return PrepareUploadResult{}, ErrInvalidAlias
	}
	if alias != "" && s.aliasExists(alias, "") {
		return PrepareUploadResult{}, ErrAliasAlreadyExists
	}

	ext, ok := media.ExtensionByMimeType(input.MimeType)
	if !ok {
		return PrepareUploadResult{}, ErrUnsupportedMediaType
	}

	storageModel, storageBackend, err := s.storageByID(ctx, input.StorageID)
	if err != nil {
		return PrepareUploadResult{}, err
	}
	if storageModel.Type != models.StorageTypeS3 {
		return PrepareUploadResult{}, media.ErrPresignUnsupported
	}

	id, err := uuid.NewV7()
	if err != nil {
		return PrepareUploadResult{}, err
	}

	record := models.Media{
		ID:           id.String(),
		StorageID:    storageModel.ID,
		OriginalName: strings.TrimSpace(input.OriginalName),
		PathKey:      mediaPathKey(id.String(), ext),
		MimeType:     input.MimeType,
		Size:         input.Size,
		Hash:         strings.TrimSpace(strings.ToLower(input.Hash)),
		Metadata:     buildMediaMetadata(alias),
	}

	pending, err := s.savePendingUpload(record, "")
	if err != nil {
		return PrepareUploadResult{}, err
	}

	url, headers, err := storageBackend.PresignPut(ctx, record.PathKey, media.ObjectMeta{
		ContentType:  record.MimeType,
		CacheControl: mediaCacheControl,
		Size:         record.Size,
	})
	if err != nil {
		_ = s.deletePendingUpload(pending.Token)
		return PrepareUploadResult{}, err
	}

	return PrepareUploadResult{
		Token:   pending.Token,
		URL:     url,
		Headers: headers,
	}, nil
}

func (s *MediaService) CompletePreparedUpload(ctx context.Context, token string) (UploadMediaResult, error) {
	pending, err := s.loadPendingUpload(token)
	if err != nil {
		return UploadMediaResult{}, err
	}

	_, storageBackend, err := s.storageByID(ctx, pending.Media.StorageID)
	if err != nil {
		_ = s.deletePendingUpload(token)
		return UploadMediaResult{}, ErrPendingUploadMissing
	}

	reader, meta, err := storageBackend.Get(ctx, pending.Media.PathKey)
	if err != nil {
		_ = s.deletePendingUpload(token)
		return UploadMediaResult{}, ErrPendingUploadMissing
	}
	reader.Close()

	if meta.Size > 0 {
		pending.Media.Size = meta.Size
	}
	if pending.Media.MimeType == "" && meta.ContentType != "" {
		pending.Media.MimeType = meta.ContentType
	}

	if width, height, err := s.readDimensions(ctx, storageBackend, pending.Media.PathKey, pending.Media.MimeType); err == nil {
		pending.Media.Metadata["width"] = width
		pending.Media.Metadata["height"] = height
	}

	existing := s.repo.GetByHash(pending.Media.Hash)
	if existing.ID != "" {
		pending.DuplicateID = existing.ID
		existingURL, _ := s.DirectURL(ctx, existing)
		pending.DuplicateURL = existingURL
		if err := s.writePendingUpload(pending); err != nil {
			return UploadMediaResult{}, err
		}

		return UploadMediaResult{
			Duplicate: &existing,
			Pending:   &pending,
		}, nil
	}

	record := s.repo.Create(pending.Media)
	s.notifyRenderInputChange(ctx)
	_ = s.deletePendingUpload(token)
	_ = s.EnqueueVariantPlan(ctx, record.ID)
	return UploadMediaResult{Media: record}, nil
}

func (s *MediaService) ConfirmPendingUpload(ctx context.Context, token string) (models.Media, error) {
	pending, err := s.loadPendingUpload(token)
	if err != nil {
		return models.Media{}, err
	}

	_, storageBackend, err := s.storageByID(ctx, pending.Media.StorageID)
	if err != nil {
		_ = s.deletePendingUpload(token)
		return models.Media{}, ErrPendingUploadMissing
	}

	reader, _, storageErr := storageBackend.Get(ctx, pending.Media.PathKey)
	if storageErr == nil {
		reader.Close()
	}
	if storageErr != nil {
		_ = s.deletePendingUpload(token)
		return models.Media{}, ErrPendingUploadMissing
	}

	alias := MediaAlias(pending.Media)
	if alias != "" && !media.IsKebabCase(alias) {
		return models.Media{}, ErrInvalidAlias
	}
	if alias != "" && s.aliasExists(alias, "") {
		return models.Media{}, ErrAliasAlreadyExists
	}

	created := s.repo.Create(pending.Media)
	s.notifyRenderInputChange(ctx)
	_ = s.deletePendingUpload(token)
	_ = s.EnqueueVariantPlan(ctx, created.ID)
	return created, nil
}

func (s *MediaService) OpenPendingUpload(ctx context.Context, token string) (io.ReadCloser, media.ObjectMeta, error) {
	pending, err := s.loadPendingUpload(token)
	if err != nil {
		return nil, media.ObjectMeta{}, err
	}

	storageBackend, err := s.localStorageByID(ctx, pending.Media.StorageID)
	if err != nil {
		return nil, media.ObjectMeta{}, ErrPendingUploadMissing
	}

	reader, meta, err := storageBackend.Get(ctx, pending.Media.PathKey)
	if err != nil {
		return nil, media.ObjectMeta{}, ErrPendingUploadMissing
	}

	meta.ContentType = pending.Media.MimeType
	meta.Size = pending.Media.Size
	return reader, meta, nil
}

func (s *MediaService) CancelPendingUpload(ctx context.Context, token string) error {
	pending, err := s.loadPendingUpload(token)
	if err != nil {
		return err
	}

	_, storageBackend, err := s.storageByID(ctx, pending.Media.StorageID)
	if err != nil {
		return ErrPendingUploadMissing
	}

	if err := storageBackend.Delete(ctx, pending.Media.PathKey); err != nil {
		return err
	}

	return s.deletePendingUpload(token)
}

func (s *MediaService) UpdateAlias(id, alias string) (models.Media, error) {
	item, err := s.GetByID(id)
	if err != nil {
		return models.Media{}, err
	}

	alias = media.NormalizeAlias(alias)
	if alias != "" && !media.IsKebabCase(alias) {
		return models.Media{}, ErrInvalidAlias
	}
	if alias != "" && s.aliasExists(alias, id) {
		return models.Media{}, ErrAliasAlreadyExists
	}

	metadata := buildMediaMetadata(alias)
	copyMediaMetadata(metadata, item.Metadata)
	item.Metadata = metadata
	item = s.repo.Update(item)
	s.notifyRenderInputChange(context.Background())
	return item, nil
}

func (s *MediaService) Delete(ctx context.Context, id string) error {
	item := s.repo.GetByIDWithVariants(id)
	if item.ID == "" {
		return ErrMediaNotFound
	}

	_, storageBackend, err := s.storageByID(ctx, item.StorageID)
	if err != nil {
		return err
	}

	for _, variant := range item.Variants {
		if variant.PathKey == "" {
			continue
		}
		if err := storageBackend.Delete(ctx, variant.PathKey); err != nil {
			return err
		}
	}

	if err := storageBackend.Delete(ctx, item.PathKey); err != nil {
		return err
	}

	if err := s.repo.Delete(id); err != nil {
		return err
	}

	s.notifyRenderInputChange(ctx)
	return nil
}

func (s *MediaService) OpenByIDAndExt(ctx context.Context, id, ext string) (io.ReadCloser, media.ObjectMeta, error) {
	item, err := s.GetByID(id)
	if err != nil {
		return nil, media.ObjectMeta{}, err
	}

	expectedExt, ok := media.ExtensionByMimeType(item.MimeType)
	if !ok || !strings.EqualFold(strings.TrimSpace(ext), expectedExt) {
		return nil, media.ObjectMeta{}, ErrMediaNotFound
	}

	storageBackend, err := s.localStorageByID(ctx, item.StorageID)
	if err != nil {
		return nil, media.ObjectMeta{}, err
	}

	reader, meta, err := storageBackend.Get(ctx, item.PathKey)
	if err != nil {
		return nil, media.ObjectMeta{}, err
	}

	meta.ContentType = item.MimeType
	meta.Size = item.Size
	return reader, meta, nil
}

func (s *MediaService) OpenVariantByPathKey(ctx context.Context, pathKey string) (io.ReadCloser, media.ObjectMeta, error) {
	variant := s.repo.GetVariantByPathKey(pathKey)
	if variant.ID == "" {
		return nil, media.ObjectMeta{}, ErrMediaNotFound
	}

	item, err := s.GetByID(variant.MediaID)
	if err != nil {
		return nil, media.ObjectMeta{}, err
	}

	storageBackend, err := s.localStorageByID(ctx, item.StorageID)
	if err != nil {
		return nil, media.ObjectMeta{}, err
	}

	reader, meta, err := storageBackend.Get(ctx, variant.PathKey)
	if err != nil {
		return nil, media.ObjectMeta{}, err
	}

	meta.ContentType = variant.MimeType
	meta.Size = variant.Size
	return reader, meta, nil
}

func (s *MediaService) PublicURL(item models.Media) (string, error) {
	ext, ok := media.ExtensionByMimeType(item.MimeType)
	if !ok {
		return "", ErrMediaNotFound
	}

	return "/uploads/" + item.ID + "." + ext, nil
}

func (s *MediaService) VariantPublicURL(variant models.MediaVariant) (string, error) {
	if _, ok := media.ExtensionByMimeType(variant.MimeType); !ok {
		return "", ErrMediaNotFound
	}

	return "/" + filepath.ToSlash(variant.PathKey), nil
}

func (s *MediaService) DirectURL(ctx context.Context, item models.Media) (string, error) {
	storageModel, storageBackend, err := s.storageByID(ctx, item.StorageID)
	if err != nil {
		return "", err
	}
	if storageModel.Type == models.StorageTypeLocal {
		return s.PublicURL(item)
	}

	return storageBackend.PublicURL(ctx, item.PathKey)
}

func (s *MediaService) VariantDirectURL(ctx context.Context, variant models.MediaVariant) (string, error) {
	item, err := s.GetByID(variant.MediaID)
	if err != nil {
		return "", err
	}
	storageModel, storageBackend, err := s.storageByID(ctx, item.StorageID)
	if err != nil {
		return "", err
	}
	if storageModel.Type == models.StorageTypeLocal {
		return s.VariantPublicURL(variant)
	}

	return storageBackend.PublicURL(ctx, variant.PathKey)
}

type mediaVariantPlanPayload struct {
	MediaID string `json:"media_id"`
}

type mediaVariantGeneratePayload struct {
	MediaID       string `json:"media_id"`
	Width         int    `json:"width"`
	MimeType      string `json:"mime_type"`
	ConfigVersion int    `json:"config_version"`
}

// variantJobMediaID returns the ID of the media whose variants job makes, ""
// for another job. All of them open the same image: one that stops Umono makes
// it likely that the others do too.
func variantJobMediaID(job models.Job) string {
	if job.Type != JobTypeMediaVariantPlan && job.Type != JobTypeMediaVariantGenerate {
		return ""
	}

	var payload mediaVariantPlanPayload
	if err := json.Unmarshal(job.Payload, &payload); err != nil {
		return ""
	}

	return payload.MediaID
}

func (s *MediaService) EnqueueVariantPlan(ctx context.Context, mediaID string) error {
	if s.jobs == nil {
		return nil
	}

	mediaID = strings.TrimSpace(mediaID)
	if mediaID == "" {
		return ErrMediaNotFound
	}

	payload, err := json.Marshal(mediaVariantPlanPayload{MediaID: mediaID})
	if err != nil {
		return err
	}

	_, err = s.jobs.Enqueue(ctx, EnqueueJobInput{
		Type:      JobTypeMediaVariantPlan,
		UniqueKey: fmt.Sprintf("%s:%s", JobTypeMediaVariantPlan, mediaID),
		Payload:   payload,
	})
	return err
}

func (s *MediaService) HandleVariantPlanJob(ctx context.Context, job models.Job, enqueuer JobEnqueuer) error {
	var payload mediaVariantPlanPayload
	if err := json.Unmarshal(job.Payload, &payload); err != nil {
		return err
	}

	item, err := s.GetByID(payload.MediaID)
	if err != nil {
		return err
	}

	_, storageBackend, err := s.storageByID(ctx, item.StorageID)
	if err != nil {
		return err
	}

	reader, _, err := storageBackend.Get(ctx, item.PathKey)
	if err != nil {
		return err
	}
	defer reader.Close()

	info, _, err := umonoimage.Inspect(reader, item.MimeType)
	if err != nil {
		return err
	}

	metadata := item.Metadata
	if metadata == nil {
		metadata = models.JSONMap{}
	}
	metadata["width"] = info.Width
	metadata["height"] = info.Height
	metadata["animated"] = info.Animated
	metadata["alpha"] = info.HasAlpha
	metadata["exif_orientation"] = info.Orientation
	metadata["variant_config_version"] = umonoimage.DefaultVariantGenerationConfig.Version
	item.Metadata = metadata
	s.repo.Update(item)

	for _, target := range umonoimage.PlanVariants(info, umonoimage.DefaultVariantGenerationConfig) {
		if s.repo.GetVariantByTarget(item.ID, target.Width, target.MimeType, umonoimage.DefaultVariantGenerationConfig.Version).ID != "" {
			continue
		}

		payload, err := json.Marshal(mediaVariantGeneratePayload{
			MediaID:       item.ID,
			Width:         target.Width,
			MimeType:      target.MimeType,
			ConfigVersion: umonoimage.DefaultVariantGenerationConfig.Version,
		})
		if err != nil {
			return err
		}

		_, err = enqueuer.Enqueue(ctx, EnqueueJobInput{
			Type:      JobTypeMediaVariantGenerate,
			UniqueKey: variantGenerateUniqueKey(item.ID, target.Width, target.MimeType, umonoimage.DefaultVariantGenerationConfig.Version),
			Payload:   payload,
		})
		if err != nil {
			return err
		}
	}

	return nil
}

func (s *MediaService) HandleVariantGenerateJob(ctx context.Context, job models.Job, _ JobEnqueuer) error {
	var payload mediaVariantGeneratePayload
	if err := json.Unmarshal(job.Payload, &payload); err != nil {
		return err
	}
	if payload.ConfigVersion == 0 {
		payload.ConfigVersion = umonoimage.DefaultVariantGenerationConfig.Version
	}
	if s.repo.GetVariantByTarget(payload.MediaID, payload.Width, payload.MimeType, payload.ConfigVersion).ID != "" {
		return nil
	}

	item, err := s.GetByID(payload.MediaID)
	if err != nil {
		return err
	}

	_, storageBackend, err := s.storageByID(ctx, item.StorageID)
	if err != nil {
		return err
	}

	reader, _, err := storageBackend.Get(ctx, item.PathKey)
	if err != nil {
		return err
	}
	defer reader.Close()

	result, err := umonoimage.GenerateVariant(reader, item.MimeType, umonoimage.VariantTarget{
		Width:    payload.Width,
		MimeType: payload.MimeType,
	}, umonoimage.DefaultVariantGenerationConfig)
	if err != nil {
		return err
	}

	ext, ok := umonoimage.ExtensionByMimeType(payload.MimeType)
	if !ok {
		return ErrUnsupportedMediaType
	}

	id, err := uuid.NewV7()
	if err != nil {
		return err
	}

	pathKey := mediaVariantPathKey(id.String(), result.Width, ext)
	if err := storageBackend.Put(ctx, pathKey, bytes.NewReader(result.Data), media.ObjectMeta{
		ContentType:  payload.MimeType,
		CacheControl: mediaCacheControl,
		Size:         int64(len(result.Data)),
	}); err != nil {
		return err
	}

	variant, err := s.repo.CreateVariant(models.MediaVariant{
		ID:       id.String(),
		MediaID:  item.ID,
		PathKey:  pathKey,
		Size:     int64(len(result.Data)),
		MimeType: payload.MimeType,
		Metadata: models.JSONMap{
			"width":            result.Width,
			"height":           result.Height,
			"source_media_id":  item.ID,
			"config_version":   payload.ConfigVersion,
			"resize_algorithm": umonoimage.DefaultVariantGenerationConfig.ResizeAlgorithm,
		},
	})
	if err != nil {
		_ = storageBackend.Delete(ctx, pathKey)
		return err
	}
	if variant.PathKey != pathKey {
		_ = storageBackend.Delete(ctx, pathKey)
	}

	return nil
}

func variantGenerateUniqueKey(mediaID string, width int, mimeType string, configVersion int) string {
	return fmt.Sprintf("%s:%s:%d:%s:v%d", JobTypeMediaVariantGenerate, mediaID, width, mimeType, configVersion)
}

func mediaPathKey(id, ext string) string {
	return filepath.Join("uploads", id+"."+ext)
}

func mediaVariantPathKey(id string, width int, ext string) string {
	return filepath.Join("uploads", "variants", fmt.Sprintf("%s_w%d.%s", id, width, ext))
}

func MediaAlias(item models.Media) string {
	if item.Metadata == nil {
		return ""
	}

	raw, ok := item.Metadata["alias"]
	if !ok {
		return ""
	}

	alias, _ := raw.(string)
	return media.NormalizeAlias(alias)
}

func buildMediaMetadata(alias string) models.JSONMap {
	metadata := models.JSONMap{}
	if alias != "" {
		metadata["alias"] = alias
	}
	return metadata
}

func copyMediaMetadata(dst, src models.JSONMap) {
	if src == nil {
		return
	}

	for key, value := range src {
		if key == "alias" {
			continue
		}
		dst[key] = value
	}
}

func (s *MediaService) aliasExists(alias, excludeID string) bool {
	found := s.repo.GetByAlias(alias)
	return found.ID != "" && found.ID != excludeID
}

func (s *MediaService) readDimensions(ctx context.Context, storageBackend media.Storage, pathKey, mimeType string) (int, int, error) {
	reader, _, err := storageBackend.Get(ctx, pathKey)
	if err != nil {
		return 0, 0, err
	}
	defer reader.Close()

	return media.DimensionsFromReader(mimeType, reader)
}

func (s *MediaService) defaultStorage(ctx context.Context) (models.Storage, media.Storage, error) {
	return s.storageByID(ctx, s.defaultStorageID())
}

func (s *MediaService) defaultStorageID() string {
	if s.optionRepo == nil {
		return DefaultLocalStorageID
	}

	option := s.optionRepo.GetOptionByKey(DefaultStorageIDOptionKey)
	if option.Value == "" {
		return DefaultLocalStorageID
	}

	return option.Value
}

func (s *MediaService) localStorageImageUploadLimitBytes() int64 {
	if s.optionRepo == nil {
		return int64(DefaultLocalStorageImageUploadLimitMB) * bytesInMegabyte
	}

	option := s.optionRepo.GetOptionByKey(LocalStorageImageUploadLimitMBOptionKey)
	limitMB, err := parseLocalStorageImageUploadLimitMB(option.Value)
	if err != nil {
		limitMB = DefaultLocalStorageImageUploadLimitMB
	}

	return int64(limitMB) * bytesInMegabyte
}

func (s *MediaService) storageByID(ctx context.Context, id string) (models.Storage, media.Storage, error) {
	storageModel, err := s.storageModelByID(id)
	if err != nil {
		return models.Storage{}, nil, err
	}

	storageBackend, err := s.storageBackend(ctx, storageModel)
	if err != nil {
		return models.Storage{}, nil, err
	}

	return storageModel, storageBackend, nil
}

func (s *MediaService) localStorageByID(ctx context.Context, id string) (media.Storage, error) {
	storageModel, err := s.storageModelByID(id)
	if err != nil {
		return nil, err
	}
	if storageModel.Type != models.StorageTypeLocal {
		return nil, ErrMediaNotFound
	}

	storageBackend, err := s.storageBackend(ctx, storageModel)
	if err != nil {
		return nil, err
	}

	return storageBackend, nil
}

func (s *MediaService) storageModelByID(id string) (models.Storage, error) {
	if strings.TrimSpace(id) == "" {
		id = DefaultLocalStorageID
	}

	storageModel := s.storageRepo.GetByID(id)
	if storageModel.ID == "" {
		return models.Storage{}, ErrStorageNotFound
	}

	return storageModel, nil
}

func (s *MediaService) storageBackend(ctx context.Context, storageModel models.Storage) (media.Storage, error) {
	switch storageModel.Type {
	case models.StorageTypeLocal:
		root := strings.TrimSpace(fmt.Sprint(storageModel.Config["root"]))
		return media.NewLocalStorage(root), nil
	case models.StorageTypeS3:
		credentials, err := s3CredentialsFromStorage(storageModel, s.secrets)
		if err != nil {
			return nil, err
		}

		return media.NewS3Storage(ctx, media.S3Config{
			Endpoint:  strings.TrimSpace(fmt.Sprint(storageModel.Config["endpoint"])),
			Region:    strings.TrimSpace(fmt.Sprint(storageModel.Config["region"])),
			Bucket:    strings.TrimSpace(fmt.Sprint(storageModel.Config["bucket"])),
			AccessKey: strings.TrimSpace(credentials.AccessKey),
			SecretKey: strings.TrimSpace(credentials.SecretKey),
		})
	default:
		return nil, ErrStorageNotFound
	}
}

func (s *MediaService) savePendingUpload(item models.Media, duplicateID string) (*PendingUpload, error) {
	token, err := uuid.NewV7()
	if err != nil {
		return nil, err
	}

	pending := &PendingUpload{
		Token:       token.String(),
		Media:       item,
		DuplicateID: duplicateID,
	}

	if err := os.MkdirAll(s.pendingDir, 0o755); err != nil {
		return nil, err
	}

	if err := s.writePendingUpload(*pending); err != nil {
		return nil, err
	}

	return pending, nil
}

func (s *MediaService) writePendingUpload(pending PendingUpload) error {
	data, err := json.Marshal(pending)
	if err != nil {
		return err
	}

	if err := os.WriteFile(s.pendingPath(pending.Token), data, 0o644); err != nil {
		return err
	}

	return nil
}

func (s *MediaService) loadPendingUpload(token string) (PendingUpload, error) {
	if !validPendingToken(token) {
		return PendingUpload{}, ErrPendingUploadMissing
	}

	data, err := os.ReadFile(s.pendingPath(token))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return PendingUpload{}, ErrPendingUploadMissing
		}
		return PendingUpload{}, err
	}

	var pending PendingUpload
	if err := json.Unmarshal(data, &pending); err != nil {
		return PendingUpload{}, err
	}

	return pending, nil
}

func (s *MediaService) deletePendingUpload(token string) error {
	if !validPendingToken(token) {
		return ErrPendingUploadMissing
	}

	err := os.Remove(s.pendingPath(token))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}

func (s *MediaService) pendingPath(token string) string {
	return filepath.Join(s.pendingDir, token+".json")
}

// validPendingToken reports whether token is a UUID in the canonical form
// savePendingUpload writes. Any other value never names a pending upload.
func validPendingToken(token string) bool {
	parsed, err := uuid.Parse(token)
	return err == nil && parsed.String() == token
}
