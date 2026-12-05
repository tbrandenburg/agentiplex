// Experiment-only authenticated HTTP boundary for the loopback A2A gateway.
// Never expose the gateway itself. No registry, agent logic or scheduling here.
package main

import (
	"bytes"
	"crypto/subtle"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"regexp"
	"strings"
	"time"
)

func main() {
	if len(os.Args) != 3 {
		log.Fatal("usage: proxy PUBLIC_ORIGIN TOKEN_FILE")
	}
	origin := os.Args[1]
	if !regexp.MustCompile(`^https://[a-z0-9-]+\.trycloudflare\.com$`).MatchString(origin) {
		log.Fatal("invalid tunnel origin")
	}
	raw, err := os.ReadFile(os.Args[2])
	if err != nil {
		log.Fatal("cannot read credential")
	}
	token := strings.TrimSpace(string(raw))
	if !regexp.MustCompile(`^[a-f0-9]{64}$`).MatchString(token) {
		log.Fatal("invalid credential")
	}
	target, _ := url.Parse("http://127.0.0.1:8001")
	p := &httputil.ReverseProxy{
		Rewrite: func(r *httputil.ProxyRequest) {
			r.SetURL(target)
			r.Out.Header.Del("Authorization")
		},
		ModifyResponse: func(r *http.Response) error {
			if r.Request.URL.Path != "/.well-known/agent-card.json" || r.StatusCode != 200 {
				return nil
			}
			defer r.Body.Close()
			data, err := io.ReadAll(io.LimitReader(r.Body, 256<<10))
			if err != nil {
				return err
			}
			var card struct {
				Interfaces []map[string]any `json:"supportedInterfaces"`
			}
			var doc map[string]json.RawMessage
			if json.Unmarshal(data, &card) != nil || json.Unmarshal(data, &doc) != nil || len(card.Interfaces) != 1 || card.Interfaces[0]["protocolBinding"] != "JSONRPC" {
				return fmt.Errorf("unexpected gateway card")
			}
			card.Interfaces[0]["url"] = origin + "/"
			doc["supportedInterfaces"], err = json.Marshal(card.Interfaces)
			if err != nil {
				return err
			}
			data, err = json.Marshal(doc)
			if err != nil {
				return err
			}
			r.Body = io.NopCloser(bytes.NewReader(data))
			r.ContentLength = int64(len(data))
			r.Header.Set("Content-Length", fmt.Sprint(len(data)))
			return nil
		},
	}
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if subtle.ConstantTimeCompare([]byte(r.Header.Get("Authorization")), []byte("Bearer "+token)) != 1 {
			http.Error(w, "authentication required", http.StatusUnauthorized)
			return
		}
		if r.URL.RawQuery != "" || r.URL.EscapedPath() != r.URL.Path {
			http.NotFound(w, r)
			return
		}
		switch {
		case r.Method == "GET" && r.URL.Path == "/.well-known/agent-card.json":
		case r.Method == "POST" && r.URL.Path == "/":
			data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 256<<10))
			var request struct{ Method string }
			if err != nil || json.Unmarshal(data, &request) != nil || (request.Method != "SendMessage" && request.Method != "GetTask") {
				http.Error(w, "unsupported request", http.StatusBadRequest)
				return
			}
			r.Body = io.NopCloser(bytes.NewReader(data))
		default:
			http.NotFound(w, r)
			return
		}
		p.ServeHTTP(w, r)
	})
	s := &http.Server{Addr: "127.0.0.1:8765", Handler: h, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 15 * time.Second, IdleTimeout: 30 * time.Second}
	log.Fatal(s.ListenAndServe())
}
