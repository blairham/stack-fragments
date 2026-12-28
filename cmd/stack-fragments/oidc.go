// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"time"
)

// identityToken returns the OIDC token to sign with: the flag's, else
// $SIGSTORE_ID_TOKEN, else the CI job's ambient token, requested with the
// sigstore audience from the job's token endpoint.
func identityToken(ctx context.Context, flagValue string, env func(string) string) (string, error) {
	if flagValue != "" {
		return flagValue, nil
	}
	if t := env("SIGSTORE_ID_TOKEN"); t != "" {
		return t, nil
	}
	reqURL, reqToken := env("ACTIONS_ID_TOKEN_REQUEST_URL"), env("ACTIONS_ID_TOKEN_REQUEST_TOKEN")
	if reqURL == "" || reqToken == "" {
		return "", errors.New("signing needs an OIDC token: pass -identity-token, set SIGSTORE_ID_TOKEN, " +
			"or run in a CI job allowed to request one (id-token: write)")
	}
	return ambientToken(ctx, reqURL, reqToken)
}

func ambientToken(ctx context.Context, reqURL, reqToken string) (string, error) {
	u, err := url.Parse(reqURL)
	if err != nil {
		return "", err
	}
	q := u.Query()
	q.Set("audience", "sigstore")
	u.RawQuery = q.Encode()
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), http.NoBody)
	if err != nil {
		return "", err
	}
	req.Header.Set("Authorization", "Bearer "+reqToken)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", err
	}
	body, rerr := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if jerr := errors.Join(rerr, resp.Body.Close()); jerr != nil {
		return "", jerr
	}
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("requesting the CI job's OIDC token: %s", resp.Status)
	}
	var out struct {
		Value string `json:"value"`
	}
	if err := json.Unmarshal(body, &out); err != nil || out.Value == "" {
		return "", fmt.Errorf("the CI job's OIDC token response holds no token: %w", err)
	}
	return out.Value, nil
}
