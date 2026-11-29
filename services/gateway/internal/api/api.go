// Package api is the public REST API. It translates HTTP/JSON into
// ConnectRPC calls to the catalog and blobstore services.
package api

import (
	"log/slog"
	"net/http"

	"github.com/saphal/overengineered-image-upload-api/gen/go/imageapi/blobstore/v1/blobstorev1connect"
	"github.com/saphal/overengineered-image-upload-api/gen/go/imageapi/catalog/v1/catalogv1connect"
)

type API struct {
	catalog        catalogv1connect.CatalogServiceClient
	blobs          blobstorev1connect.BlobStoreServiceClient
	log            *slog.Logger
	maxUploadBytes int64
}

func New(catalog catalogv1connect.CatalogServiceClient, blobs blobstorev1connect.BlobStoreServiceClient, log *slog.Logger, maxUploadBytes int64) *API {
	return &API{catalog: catalog, blobs: blobs, log: log, maxUploadBytes: maxUploadBytes}
}

// Handler returns the routed, middleware-wrapped HTTP handler.
func (a *API) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /v1/images", a.createImage)
	mux.HandleFunc("GET /v1/images", a.listImages)
	mux.HandleFunc("GET /v1/images/{id}", a.getImage)
	mux.HandleFunc("PATCH /v1/images/{id}", a.updateTags)
	mux.HandleFunc("DELETE /v1/images/{id}", a.deleteImage)
	mux.HandleFunc("GET /v1/images/{id}/content", a.getContent)
	mux.HandleFunc("GET /v1/images/{id}/thumbnail", a.getThumbnail)
	return a.withRequestLog(mux)
}
