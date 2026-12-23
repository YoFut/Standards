//go:build ignore

package service

import "net/http"

func handler(http.ResponseWriter, *http.Request) {}

func Register(mux *http.ServeMux) {
	mux.HandleFunc("/api/orders", handler)
}
