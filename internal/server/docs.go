package server

// OpenAPI document and Swagger UI. The spec is generated from the /v1 route
// table (internal/openapi) once at startup and cached. Swagger UI is vendored and
// served from the binary (go:embed), so /docs works offline and in distroless.

import (
	"context"
	"embed"
	"encoding/json"
	"fmt"
	"io/fs"
	"net/http"

	"x-rest-api/internal/httpcache"
	"x-rest-api/internal/logging"
	"x-rest-api/internal/openapi"
	"x-rest-api/internal/version"
)

//go:embed static/swagger-ui-bundle.js static/swagger-ui.css
var docsAssets embed.FS

// faviconSVG is the site icon, served at /favicon.svg and reused as the sign-in
// logo. It is a separate embed from docsAssets, so it stays out of /docs-static/.
//
//go:embed static/favicon.svg
var faviconSVG []byte

// jsonContentType is the content type of every JSON document served here.
const jsonContentType = "application/json; charset=utf-8"

// docsHTMLFormat loads the vendored Swagger UI against /openapi.json. No CDN.
// The two %s are the content-versioned asset URLs.
const docsHTMLFormat = `<!DOCTYPE html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>x-rest-api — API docs</title>
<link rel="icon" type="image/svg+xml" href="/favicon.svg">
<link rel="stylesheet" href="%s">
</head>
<body>
<div id="swagger-ui"></div>
<script src="%s"></script>
<script>
window.onload = function () {
  window.ui = SwaggerUIBundle({ url: "/openapi.json", dom_id: "#swagger-ui" });
};
</script>
</body>
</html>`

// docsShell renders the Swagger UI page with content-versioned asset URLs, so a
// browser fetches a rebuilt bundle instead of replaying its cached copy.
func docsShell() []byte {
	return fmt.Appendf(nil, docsHTMLFormat,
		docsAssetURL("swagger-ui.css"), docsAssetURL("swagger-ui-bundle.js"))
}

// docsAssetURL returns one vendored asset path carrying a content hash.
func docsAssetURL(name string) string {
	return httpcache.AssetURL(docsAssets, "static/"+name, "/docs-static/"+name)
}

// v1Description introduces the /v1 document: how to authenticate and the shape
// of every response.
const v1Description = "The native x-rest-api surface over x.com. Every operation needs " +
	"`Authorization: Bearer <key>`, a key created in the admin panel. A success wraps the " +
	"payload as `{\"data\": ...}`; a failure is `{\"error\": {\"code\": ..., \"message\": ...}}`. " +
	"Every reply names its request in `X-Request-Id`. List reads " +
	"take `X-Cursor` and `X-Count` request headers and return the next cursor in the " +
	"`X-Next-Cursor` header (and `next_cursor` in JSON). `Accept` picks the reply form each " +
	"operation lists: `application/json` (the default), `text/csv` for lists, " +
	"`application/rss+xml` for tweet lists, `application/vnd.x-rest-api.raw+json` for the " +
	"unparsed x.com reply; any other is a 406. Send `X-Account: <handle>` to pin a read to one account; " +
	"account-scoped reads and every write need it or a key bound to an account. A bound key " +
	"that names another account gets a 403."

// v1Spec builds the /v1 OpenAPI document from the route table, labelled with
// ver and pointed at serverURL.
func v1Spec(routes []apiRoute, ver, serverURL string) map[string]any {
	meta := make([]openapi.Route, len(routes))
	for i, rt := range routes {
		meta[i] = rt.Route
	}
	return openapi.Build("x-rest-api", v1Description, ver, serverURL, errorCodes, meta)
}

// marshalSpec encodes an OpenAPI document. A failure is returned, never
// replaced by a stub, so a broken document stops the server at startup instead
// of being served as an empty spec.
func marshalSpec(doc map[string]any) ([]byte, error) {
	b, err := json.Marshal(doc)
	if err != nil {
		return nil, fmt.Errorf("openapi: marshal spec: %w", err)
	}
	return b, nil
}

// buildSpec generates and caches the /v1 OpenAPI document.
func (s *Server) buildSpec(routes []apiRoute) error {
	v1, err := marshalSpec(v1Spec(routes, version.Version, "/"))
	if err != nil {
		return err
	}
	s.spec = v1
	return nil
}

// docsStatic serves the vendored Swagger UI assets under /docs-static/ with a
// content ETag, because an embedded file carries no usable ModTime.
func docsStatic() http.Handler {
	sub, err := fs.Sub(docsAssets, "static")
	if err != nil {
		logging.Errorf(context.Background(), "openapi: docs static fs: %v", err)
		return http.NotFoundHandler()
	}
	return httpcache.FS(sub, httpcache.Asset)
}
