package main

import (
	"crypto/subtle"
	"log"
	"net/http"
	"slices"
	"strings"
)

type client struct {
	system string
	token  string
	scopes []string
}

// parseClientKeys reads lucos_creds' "system:environment=token|scope,scope;…" format, keyed by basic auth user name.
func parseClientKeys(raw string) map[string]client {
	clients := map[string]client{}
	for _, entry := range strings.Split(raw, ";") {
		if strings.TrimSpace(entry) == "" {
			continue
		}
		name, value, hasValue := strings.Cut(entry, "=")
		system, environment, hasEnvironment := strings.Cut(name, ":")
		token, scopeList, _ := strings.Cut(value, "|")
		system, environment, token = strings.TrimSpace(system), strings.TrimSpace(environment), strings.TrimSpace(token)
		if !hasValue || !hasEnvironment || system == "" || environment == "" || token == "" {
			log.Print("ignoring a malformed CLIENT_KEYS entry") // never log the entry, it may hold a key
			continue
		}
		var scopes []string
		for _, scope := range strings.Split(scopeList, ",") {
			scopes = append(scopes, strings.TrimSpace(scope))
		}
		clients[system+"-"+environment] = client{system, token, scopes}
	}
	return clients
}

// authorise returns the client's system, or writes a 401 or 403 and returns false.
func authorise(w http.ResponseWriter, r *http.Request, clients map[string]client, scope string) (string, bool) {
	user, password, ok := r.BasicAuth()
	found, known := clients[user]
	if !ok || !known || subtle.ConstantTimeCompare([]byte(password), []byte(found.token)) != 1 {
		w.Header().Set("WWW-Authenticate", `Basic realm="lucos_images"`)
		http.Error(w, "Authentication Failed", http.StatusUnauthorized)
		return "", false
	}
	if !slices.Contains(found.scopes, scope) {
		http.Error(w, "Insufficient Scope", http.StatusForbidden)
		return "", false
	}
	return found.system, true
}
