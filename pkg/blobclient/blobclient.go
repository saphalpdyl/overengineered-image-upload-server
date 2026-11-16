// Package blobclient wraps the streaming BlobStoreService RPCs with plain
// io.Reader / io.ReadCloser helpers.
package blobclient

import (
	"context"
	"errors"
	"io"

	"connectrpc.com/connect"

	blobstorev1 "github.com/saphal/overengineered-image-upload-api/gen/go/imageapi/blobstore/v1"
	"github.com/saphal/overengineered-image-upload-api/gen/go/imageapi/blobstore/v1/blobstorev1connect"
)

const chunkSize = 256 << 10

// Upload streams r to the blobstore.
func Upload(ctx context.Context, c blobstorev1connect.BlobStoreServiceClient, filename string, r io.Reader) (*blobstorev1.UploadBlobResponse, error) {
	// Cancelling aborts the RPC, so a failed read never gets committed as a
	// (truncated) blob.
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	stream := c.UploadBlob(ctx)
	if err := stream.Send(&blobstorev1.UploadBlobRequest{Payload: &blobstorev1.UploadBlobRequest_Filename{Filename: filename}}); err != nil {
		return closeWith(stream, err)
	}
	buf := make([]byte, chunkSize)
	for {
		n, err := io.ReadFull(r, buf)
		if n > 0 {
			chunk := &blobstorev1.UploadBlobRequest{Payload: &blobstorev1.UploadBlobRequest_Chunk{Chunk: buf[:n]}}
			if serr := stream.Send(chunk); serr != nil {
				// The server closed the stream (e.g. rejected the content);
				// its real error comes back from CloseAndReceive.
				return closeWith(stream, serr)
			}
		}
		if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
			break
		}
		if err != nil {
			cancel()
			_, _ = stream.CloseAndReceive()
			return nil, err
		}
	}
	res, err := stream.CloseAndReceive()
	if err != nil {
		return nil, err
	}
	return res.Msg, nil
}

func closeWith(stream *connect.ClientStreamForClient[blobstorev1.UploadBlobRequest, blobstorev1.UploadBlobResponse], sendErr error) (*blobstorev1.UploadBlobResponse, error) {
	if _, err := stream.CloseAndReceive(); err != nil {
		return nil, err
	}
	return nil, sendErr
}

// Download returns the blob metadata and a reader over its bytes. The
// caller must Close the reader.
func Download(ctx context.Context, c blobstorev1connect.BlobStoreServiceClient, digest string) (*blobstorev1.Blob, io.ReadCloser, error) {
	stream, err := c.DownloadBlob(ctx, connect.NewRequest(&blobstorev1.DownloadBlobRequest{Digest: digest}))
	if err != nil {
		return nil, nil, err
	}
	if !stream.Receive() {
		err := stream.Err()
		stream.Close()
		if err == nil {
			err = errors.New("blobstore closed the stream without metadata")
		}
		return nil, nil, err
	}
	return stream.Msg().GetBlob(), &reader{stream: stream}, nil
}

type reader struct {
	stream *connect.ServerStreamForClient[blobstorev1.DownloadBlobResponse]
	buf    []byte
}

func (r *reader) Read(p []byte) (int, error) {
	for len(r.buf) == 0 {
		if !r.stream.Receive() {
			if err := r.stream.Err(); err != nil {
				return 0, err
			}
			return 0, io.EOF
		}
		r.buf = r.stream.Msg().GetChunk()
	}
	n := copy(p, r.buf)
	r.buf = r.buf[n:]
	return n, nil
}

func (r *reader) Close() error { return r.stream.Close() }
