package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"strconv"
	"strings"

	"connectrpc.com/connect"

	catalogv1 "github.com/saphal/overengineered-image-upload-api/gen/go/imageapi/catalog/v1"
	"github.com/saphal/overengineered-image-upload-api/pkg/blobclient"
)

const maxTagsFieldBytes = 64 << 10

// createImage accepts either:
//
//	multipart/form-data  fields: file (required), tags (JSON object, optional)
//	application/json     {"blob_digest": "...", "original_filename": "...", "tags": {...}}
//
// The JSON form creates a new record for an already-stored file, so several
// records (each with its own tags) can reference the same bytes. Uploading
// identical bytes via multipart has the same effect.
func (a *API) createImage(w http.ResponseWriter, r *http.Request) {
	mediaType, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	var (
		req   *catalogv1.CreateImageRequest
		dedup bool
		err   error
	)
	switch mediaType {
	case "multipart/form-data":
		r.Body = http.MaxBytesReader(w, r.Body, a.maxUploadBytes+maxTagsFieldBytes+(1<<20))
		req, dedup, err = a.readMultipartCreate(r)
	case "application/json":
		req = &catalogv1.CreateImageRequest{}
		err = decodeJSON(r, &struct {
			BlobDigest       *string            `json:"blob_digest"`
			OriginalFilename *string            `json:"original_filename"`
			Tags             *map[string]string `json:"tags"`
		}{&req.BlobDigest, &req.OriginalFilename, &req.Tags})
		if err == nil && req.BlobDigest == "" {
			err = badRequest("blob_digest is required")
		}
	default:
		err = &httpError{status: http.StatusUnsupportedMediaType, code: "unsupported_media_type",
			message: "use multipart/form-data (upload) or application/json (reference an existing blob)"}
	}
	if err != nil {
		a.writeError(w, r, err)
		return
	}

	res, err := a.catalog.CreateImage(r.Context(), connect.NewRequest(req))
	if err != nil {
		a.writeError(w, r, err)
		return
	}
	img := res.Msg.GetImage()
	w.Header().Set("Location", "/v1/images/"+img.GetId())
	w.Header().Set("X-Blob-Deduplicated", strconv.FormatBool(dedup))
	writeJSON(w, http.StatusCreated, toJSON(img))
}

// readMultipartCreate streams the file part straight to the blobstore; the
// upload is never buffered whole in the gateway.
func (a *API) readMultipartCreate(r *http.Request) (*catalogv1.CreateImageRequest, bool, error) {
	mr, err := r.MultipartReader()
	if err != nil {
		return nil, false, badRequest("invalid multipart body: " + err.Error())
	}
	req := &catalogv1.CreateImageRequest{}
	var (
		haveFile bool
		dedup    bool
	)
	for {
		part, err := mr.NextPart()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, false, bodyError(err)
		}
		switch part.FormName() {
		case "tags":
			raw, err := io.ReadAll(io.LimitReader(part, maxTagsFieldBytes))
			if err != nil {
				return nil, false, bodyError(err)
			}
			if err := json.Unmarshal(raw, &req.Tags); err != nil {
				return nil, false, badRequest(`"tags" must be a JSON object of string values, e.g. {"camera":"X-T5"}`)
			}
		case "file":
			if haveFile {
				return nil, false, badRequest("only one file per request")
			}
			haveFile = true
			req.OriginalFilename = part.FileName()
			up, err := blobclient.Upload(r.Context(), a.blobs, part.FileName(), part)
			if err != nil {
				return nil, false, bodyError(err)
			}
			req.BlobDigest = up.GetBlob().GetDigest()
			dedup = up.GetDeduplicated()
		}
		part.Close()
	}
	if !haveFile {
		return nil, false, badRequest(`multipart field "file" is required`)
	}
	return req, dedup, nil
}

func (a *API) getImage(w http.ResponseWriter, r *http.Request) {
	res, err := a.catalog.GetImage(r.Context(), connect.NewRequest(&catalogv1.GetImageRequest{Id: r.PathValue("id")}))
	if err != nil {
		a.writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, toJSON(res.Msg.GetImage()))
}

// listImages supports:
//
//	?tag=key=value   (repeatable; all must match)
//	?blob_digest=sha256:...  (records sharing the same stored file)
//	?limit=20&offset=0
func (a *API) listImages(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	req := &catalogv1.ListImagesRequest{BlobDigest: q.Get("blob_digest")}
	for _, t := range q["tag"] {
		k, v, ok := strings.Cut(t, "=")
		if !ok || k == "" {
			a.writeError(w, r, badRequest(fmt.Sprintf("tag filter %q must look like key=value", t)))
			return
		}
		req.TagFilters = append(req.TagFilters, &catalogv1.TagFilter{Key: k, Value: v})
	}
	var err error
	if req.Limit, err = intParam(q.Get("limit")); err != nil {
		a.writeError(w, r, badRequest("limit must be an integer"))
		return
	}
	if req.Offset, err = intParam(q.Get("offset")); err != nil {
		a.writeError(w, r, badRequest("offset must be an integer"))
		return
	}
	if err := exifFilters(q, req); err != nil {
		a.writeError(w, r, err)
		return
	}

	res, err := a.catalog.ListImages(r.Context(), connect.NewRequest(req))
	if err != nil {
		a.writeError(w, r, err)
		return
	}
	items := make([]imageJSON, len(res.Msg.GetImages()))
	for i, img := range res.Msg.GetImages() {
		items[i] = toJSON(img)
	}
	writeJSON(w, http.StatusOK, map[string]any{"images": items})
}

// updateTags applies a JSON merge patch (RFC 7396) to the tags:
//
//	{"tags": {"camera": "X-T5", "draft": null}}
//
// sets "camera" and removes "draft"; other tags are untouched.
func (a *API) updateTags(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Tags map[string]*string `json:"tags"`
	}
	if err := decodeJSON(r, &body); err != nil {
		a.writeError(w, r, err)
		return
	}
	if body.Tags == nil {
		a.writeError(w, r, badRequest(`body must contain a "tags" object`))
		return
	}
	req := &catalogv1.UpdateImageTagsRequest{Id: r.PathValue("id"), Upsert: map[string]string{}}
	for k, v := range body.Tags {
		if v == nil {
			req.Remove = append(req.Remove, k)
		} else {
			req.Upsert[k] = *v
		}
	}
	res, err := a.catalog.UpdateImageTags(r.Context(), connect.NewRequest(req))
	if err != nil {
		a.writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, toJSON(res.Msg.GetImage()))
}

// deleteImage removes the record, its tags and its metadata. The stored file
// stays, so other records that reference it keep working.
func (a *API) deleteImage(w http.ResponseWriter, r *http.Request) {
	_, err := a.catalog.DeleteImage(r.Context(), connect.NewRequest(&catalogv1.DeleteImageRequest{Id: r.PathValue("id")}))
	if err != nil {
		a.writeError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *API) getContent(w http.ResponseWriter, r *http.Request) {
	img, ok := a.lookup(w, r)
	if !ok {
		return
	}
	a.streamBlob(w, r, img.GetBlobDigest(), img.GetOriginalFilename())
}

func (a *API) getThumbnail(w http.ResponseWriter, r *http.Request) {
	img, ok := a.lookup(w, r)
	if !ok {
		return
	}
	if img.GetThumbnailDigest() == "" {
		a.writeError(w, r, &httpError{status: http.StatusNotFound, code: "thumbnail_not_available",
			message: "thumbnail not available; image status is " + statusName(img.GetStatus())})
		return
	}
	a.streamBlob(w, r, img.GetThumbnailDigest(), "")
}

func (a *API) lookup(w http.ResponseWriter, r *http.Request) (*catalogv1.Image, bool) {
	res, err := a.catalog.GetImage(r.Context(), connect.NewRequest(&catalogv1.GetImageRequest{Id: r.PathValue("id")}))
	if err != nil {
		a.writeError(w, r, err)
		return nil, false
	}
	return res.Msg.GetImage(), true
}

func (a *API) streamBlob(w http.ResponseWriter, r *http.Request, digest, filename string) {
	etag := `"` + digest + `"`
	if r.Header.Get("If-None-Match") == etag {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	blob, rc, err := blobclient.Download(r.Context(), a.blobs, digest)
	if err != nil {
		a.writeError(w, r, err)
		return
	}
	defer rc.Close()
	h := w.Header()
	h.Set("Content-Type", blob.GetContentType())
	h.Set("Content-Length", strconv.FormatInt(blob.GetSizeBytes(), 10))
	h.Set("ETag", etag) // content-addressed, so the digest is a perfect ETag
	if filename != "" {
		h.Set("Content-Disposition", mime.FormatMediaType("inline", map[string]string{"filename": filename}))
	}
	w.WriteHeader(http.StatusOK)
	if _, err := io.Copy(w, rc); err != nil {
		a.log.WarnContext(r.Context(), "streaming blob aborted", "digest", digest, "error", err)
	}
}

func intParam(s string) (int32, error) {
	if s == "" {
		return 0, nil
	}
	n, err := strconv.ParseInt(s, 10, 32)
	return int32(n), err
}
