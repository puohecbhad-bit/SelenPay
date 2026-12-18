package main

import (
	"archive/zip"
	"bytes"
	"embed"
	"net/http"
	"sync"
)

// The archive is built from an explicit list of build inputs. Never walk
// the runtime directory, which can contain credentials or payment records.
//
//go:embed LICENSE licenses/COMMERCIAL.md licenses/TokenRouter.LICENSE README.md .gitignore docs/gateway.md Dockerfile .dockerignore .env.example compose.yaml go.mod go.sum
//go:embed admin.go session.go epay.go gateway_test.go main.go shop.go source.go store.go worker.go
//go:embed internal/shuzifaclient/*.go internal/shuzifaclient/LICENSE web/embed.go web/*.html web/assets/*.js web/assets/*.css web/assets/moon.svg web/assets/moon-albedo.webp
var sources embed.FS

var sourceZip = sync.OnceValue(func() []byte {
	var buf bytes.Buffer
	archive := zip.NewWriter(&buf)
	if err := archive.AddFS(sources); err != nil {
		panic(err)
	}
	if err := archive.Close(); err != nil {
		panic(err)
	}
	return buf.Bytes()
})

func downloadSource(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", `attachment; filename="selenpay.zip"`)
	_, _ = w.Write(sourceZip())
}
