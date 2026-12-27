// Local images (plans/17, phase 6 groundwork): upload a photo or screenshot
// into the content-addressed media store, attach it to an item, and serve it
// back. The store enforces the cap and hashes while streaming; this layer adds
// the image allowlist, a bounded thumbnail and the item/media rows.
package httpapi

import (
	"context"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"os"
	"path"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/AutumnsGrove/Harbor/server/internal/canon"
	"github.com/AutumnsGrove/Harbor/server/internal/media"
	"github.com/AutumnsGrove/Harbor/server/internal/model"
	"github.com/AutumnsGrove/Harbor/server/internal/store"
)

const (
	mediaRefPrefix  = "media:"
	maxUploadImages = 10
	maxUploadBody   = int64(media.MaxBlobBytes)*maxUploadImages + (1 << 20)
)

var (
	errNoImages      = errors.New("no image was uploaded")
	errUnsupported   = errors.New("that is not a picture Harbor can use")
	errTooManyImages = errors.New("too many images in one upload")
	errNotMultipart  = errors.New("upload must be multipart/form-data")
)

type mediaDTO struct {
	ID          string          `json:"id"`
	Kind        model.MediaKind `json:"kind"`
	Filename    string          `json:"filename"`
	ContentType string          `json:"contentType"`
	Bytes       int64           `json:"bytes"`
	SHA256      string          `json:"sha256"`
	Width       *int            `json:"width,omitempty"`
	Height      *int            `json:"height,omitempty"`
	URL         string          `json:"url"`
	ThumbURL    string          `json:"thumbUrl"`
	CreatedAt   time.Time       `json:"createdAt"`
}

func toMediaDTO(m model.Media) mediaDTO {
	return mediaDTO{
		ID: m.ID, Kind: m.Kind, Filename: m.Filename, ContentType: m.ContentType,
		Bytes: m.Bytes, SHA256: m.SHA256, Width: m.Width, Height: m.Height,
		URL: "/api/media/" + m.SHA256, ThumbURL: "/api/media/" + m.SHA256 + "/thumb",
		CreatedAt: m.CreatedAt,
	}
}

func mediaRef(sha string) string { return mediaRefPrefix + sha }

func mediaRefSHA(ref string) (string, bool) {
	if !strings.HasPrefix(ref, mediaRefPrefix) {
		return "", false
	}
	sha := strings.TrimPrefix(ref, mediaRefPrefix)
	return sha, media.IsHash(sha)
}

// mediaByPath serves GET/HEAD /api/media/<sha> and /api/media/<sha>/thumb.
func (s *Server) mediaByPath(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	rest := strings.TrimPrefix(r.URL.Path, "/api/media/")
	sha, tail, hasTail := strings.Cut(rest, "/")
	if !media.IsHash(sha) || (hasTail && tail != "thumb") || s.library == nil || s.mediaStore == nil {
		writeError(w, http.StatusNotFound, "no such image")
		return
	}
	s.serveMediaBlob(w, r, sha, hasTail)
}

// serveMediaBlob writes a stored original or its derived JPEG thumbnail. It
// uses ServeContent so Range, HEAD, ETag and Last-Modified are handled by the
// standard library and cached immutably because the path is the content hash.
func (s *Server) serveMediaBlob(w http.ResponseWriter, r *http.Request, sha string, thumb bool) {
	if s.library == nil || s.mediaStore == nil {
		writeError(w, http.StatusNotFound, "no such image")
		return
	}
	rows, err := s.library.MediaBySHA(r.Context(), sha)
	if err != nil {
		s.log.Error("reading media metadata", "error", err, "sha", sha)
		writeError(w, http.StatusInternalServerError, "could not read the image")
		return
	}
	if len(rows) == 0 {
		writeError(w, http.StatusNotFound, "no such image")
		return
	}
	contentType := rows[0].ContentType
	var file *os.File
	if thumb {
		if ok, _ := s.mediaStore.HasThumb(sha); ok {
			if f, err := s.mediaStore.OpenThumb(sha); err == nil {
				file = f
				contentType = "image/jpeg"
			}
		}
	}
	if file == nil {
		f, err := s.mediaStore.OpenFile(sha)
		if err != nil {
			writeError(w, http.StatusNotFound, "no such image")
			return
		}
		file = f
	}
	defer func() { _ = file.Close() }()
	info, err := file.Stat()
	if err != nil {
		writeError(w, http.StatusNotFound, "no such image")
		return
	}
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Cache-Control", "private, max-age=31536000, immutable")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	http.ServeContent(w, r, "", info.ModTime(), file)
}

type uploadedImage struct {
	blob        *media.Blob
	filename    string
	contentType string
	width       int
	height      int
}

func allowedImageType(ct string) bool {
	switch ct {
	case "image/png", "image/jpeg", "image/gif", "image/webp":
		return true
	}
	return false
}

func cleanFilename(raw string) string {
	name := strings.ReplaceAll(strings.TrimSpace(raw), "\\", "/")
	name = path.Base(name)
	if name == "." || name == "/" || name == "" {
		return "image"
	}
	if len(name) > 200 {
		name = name[:200]
	}
	return name
}

// readImagePart streams one multipart file into the media store, validates it
// as an image we can thumbnail, and stores the derived JPEG. A refused upload
// removes only a blob this call created, never one another item already uses.
func (s *Server) readImagePart(part *multipart.Part) (*uploadedImage, error) {
	filename := cleanFilename(part.FileName())
	blob, err := s.mediaStore.Put(part)
	if err != nil {
		return nil, err
	}
	fail := func(err error) (*uploadedImage, error) {
		if !blob.Existed {
			_ = s.mediaStore.Remove(blob.SHA)
		}
		return nil, err
	}
	f, err := s.mediaStore.Open(blob.SHA)
	if err != nil {
		return fail(err)
	}
	head := make([]byte, 512)
	n, readErr := io.ReadFull(f, head)
	_ = f.Close()
	if readErr != nil && !errors.Is(readErr, io.ErrUnexpectedEOF) && !errors.Is(readErr, io.EOF) {
		return fail(readErr)
	}
	contentType := http.DetectContentType(head[:n])
	if !allowedImageType(contentType) {
		return fail(errUnsupported)
	}
	f2, err := s.mediaStore.Open(blob.SHA)
	if err != nil {
		return fail(err)
	}
	thumb, err := media.Thumbnail(f2, media.ThumbLongEdge)
	_ = f2.Close()
	if err != nil {
		if errors.Is(err, media.ErrTooManyPixels) {
			return fail(fmt.Errorf("%w: %v", errUnsupported, err))
		}
		return fail(fmt.Errorf("%w: %v", errUnsupported, err))
	}
	if err := s.mediaStore.PutThumb(blob.SHA, thumb.JPEG); err != nil {
		return fail(err)
	}
	return &uploadedImage{
		blob: blob, filename: filename, contentType: contentType,
		width: thumb.SrcWidth, height: thumb.SrcHeight,
	}, nil
}

// readUpload parses a bounded multipart body. Text fields are url, note, title
// and readLater; image bytes arrive in one or more "image" parts.
func (s *Server) readUpload(r *http.Request) (map[string]string, []*uploadedImage, error) {
	fields := map[string]string{}
	mr, err := r.MultipartReader()
	if err != nil {
		return nil, nil, errNotMultipart
	}
	var images []*uploadedImage
	cleanup := func() {
		for _, img := range images {
			if !img.blob.Existed {
				_ = s.mediaStore.Remove(img.blob.SHA)
			}
		}
	}
	for {
		part, err := mr.NextPart()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			cleanup()
			return nil, nil, err
		}
		name := part.FormName()
		if name == "image" {
			if len(images) >= maxUploadImages {
				_ = part.Close()
				cleanup()
				return nil, nil, errTooManyImages
			}
			img, err := s.readImagePart(part)
			_ = part.Close()
			if err != nil {
				cleanup()
				return nil, nil, err
			}
			images = append(images, img)
			continue
		}
		switch name {
		case "url", "note", "title", "readLater":
			raw, err := io.ReadAll(io.LimitReader(part, 256<<10))
			_ = part.Close()
			if err != nil {
				cleanup()
				return nil, nil, err
			}
			fields[name] = string(raw)
		default:
			_, _ = io.Copy(io.Discard, io.LimitReader(part, 64<<10))
			_ = part.Close()
		}
	}
	return fields, images, nil
}

func cleanupNewImages(s *Server, images []*uploadedImage) {
	for _, img := range images {
		if img != nil && !img.blob.Existed {
			_ = s.mediaStore.Remove(img.blob.SHA)
		}
	}
}

func writeUploadError(w http.ResponseWriter, err error) {
	var maxErr *http.MaxBytesError
	switch {
	case errors.Is(err, errNotMultipart):
		writeError(w, http.StatusBadRequest, err.Error())
	case errors.Is(err, errNoImages):
		writeError(w, http.StatusBadRequest, "add at least one image")
	case errors.Is(err, errTooManyImages):
		writeError(w, http.StatusBadRequest, fmt.Sprintf("attach at most %d images at once", maxUploadImages))
	case errors.Is(err, media.ErrTooLarge), errors.As(err, &maxErr):
		writeError(w, http.StatusRequestEntityTooLarge, "that image is larger than the 25 MB limit")
	case errors.Is(err, errUnsupported):
		writeError(w, http.StatusUnsupportedMediaType, "that is not a picture Harbor can use (PNG, JPEG, GIF or WebP under 50 MP)")
	default:
		writeError(w, http.StatusInternalServerError, "could not store that image")
	}
}

func fieldTrue(raw string) bool {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "1", "true", "on", "yes":
		return true
	}
	return false
}

func titleFromFilename(name string) string {
	base := path.Base(strings.ReplaceAll(name, "\\", "/"))
	ext := path.Ext(base)
	base = strings.TrimSpace(strings.TrimSuffix(base, ext))
	if base == "" {
		return "Image"
	}
	return base
}

// attachImages records the uploaded blobs against an item and, when the item
// has no cover yet, makes the first new image its cover so the card shows it.
func (s *Server) attachImages(ctx context.Context, itemID string, images []*uploadedImage) (model.Item, error) {
	now := time.Now().UTC()
	for _, img := range images {
		w, h := img.width, img.height
		if _, err := s.library.AddMedia(ctx, model.Media{
			ItemID: itemID, Kind: model.MediaImage, Filename: img.filename,
			ContentType: img.contentType, Bytes: img.blob.Bytes, SHA256: img.blob.SHA,
			Width: &w, Height: &h, LocalPath: img.blob.Path, DerivedAt: &now,
		}); err != nil {
			return model.Item{}, err
		}
	}
	item, err := s.library.GetItem(ctx, itemID)
	if err != nil {
		return model.Item{}, err
	}
	if len(images) > 0 && coverRef(item) == "" {
		custom := store.CoverCustom
		updated, err := s.library.UpdateItem(ctx, itemID, store.ItemPatch{
			CoverSource: &custom, CoverKey: mediaRef(images[0].blob.SHA),
		})
		if err != nil {
			return model.Item{}, err
		}
		return updated, nil
	}
	return item, nil
}

// uploadItem is POST /api/items/upload: the composer's image save. With a URL
// it creates or merges that link and attaches the pictures; without one it
// creates a ready image item titled from the first filename.
func (s *Server) uploadItem(w http.ResponseWriter, r *http.Request) {
	if !s.requireLibrary(w) {
		return
	}
	if s.mediaStore == nil {
		writeError(w, http.StatusServiceUnavailable, "pictures are not available right now")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxUploadBody)
	fields, images, err := s.readUpload(r)
	if err != nil {
		writeUploadError(w, err)
		return
	}
	if len(images) == 0 {
		writeUploadError(w, errNoImages)
		return
	}
	ctx := r.Context()
	note := fields["note"]
	title := strings.TrimSpace(fields["title"])
	readLater := fieldTrue(fields["readLater"])
	rawURL := strings.TrimSpace(fields["url"])
	var item model.Item
	var merged bool
	if rawURL != "" {
		canonical, err := canon.CanonicalURL(rawURL)
		if err != nil {
			cleanupNewImages(s, images)
			writeError(w, http.StatusUnprocessableEntity, err.Error())
			return
		}
		in := store.ItemInput{
			ID: uuid.NewString(), URL: &canonical, URLOriginal: rawURL,
			Title: title, Note: note, ReadLater: readLater, Source: model.SourceApp,
		}
		if in.Title == "" {
			in.Title = canonical
		}
		item, merged, err = s.library.MergeItem(ctx, in)
		if err != nil {
			cleanupNewImages(s, images)
			s.log.Error("saving an image save", "error", err)
			writeError(w, http.StatusInternalServerError, "could not save the item")
			return
		}
	} else {
		if title == "" {
			title = titleFromFilename(images[0].filename)
		}
		in := store.ItemInput{
			ID: uuid.NewString(), Title: title, Note: note,
			Kind: model.KindImage, KindSource: model.KindSourceManual,
			Source: model.SourceApp, ReadLater: readLater,
			State: model.StateReady, PromptVersion: model.ImageVersion,
		}
		item, merged, err = s.library.MergeItem(ctx, in)
		if err != nil {
			cleanupNewImages(s, images)
			s.log.Error("saving an image item", "error", err)
			writeError(w, http.StatusInternalServerError, "could not save the image")
			return
		}
	}
	updated, err := s.attachImages(ctx, item.ID, images)
	if err != nil {
		s.log.Error("attaching the uploaded images", "error", err)
		writeError(w, http.StatusInternalServerError, "could not attach the images")
		return
	}
	writeJSON(w, http.StatusCreated, saveResponse{Item: s.detail(r, updated), Merged: merged})
}

// attachMedia is POST /api/items/{id}/media: add pictures to an existing item.
func (s *Server) attachMedia(w http.ResponseWriter, r *http.Request, id string) {
	if !s.requireLibrary(w) {
		return
	}
	if s.mediaStore == nil {
		writeError(w, http.StatusServiceUnavailable, "pictures are not available right now")
		return
	}
	item, err := s.library.GetItem(r.Context(), id)
	switch {
	case errors.Is(err, store.ErrNotFound):
		writeError(w, http.StatusNotFound, "no such item")
		return
	case err != nil:
		s.log.Error("reading an item for pictures", "error", err, "id", id)
		writeError(w, http.StatusInternalServerError, "could not read the item")
		return
	case item.DeletedAt != nil:
		writeError(w, http.StatusConflict, "restore this item before adding pictures")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxUploadBody)
	_, images, err := s.readUpload(r)
	if err != nil {
		writeUploadError(w, err)
		return
	}
	if len(images) == 0 {
		writeUploadError(w, errNoImages)
		return
	}
	updated, err := s.attachImages(r.Context(), item.ID, images)
	if err != nil {
		s.log.Error("attaching pictures", "error", err, "id", id)
		writeError(w, http.StatusInternalServerError, "could not attach the pictures")
		return
	}
	writeJSON(w, http.StatusOK, itemResponse{Item: s.detail(r, updated)})
}
