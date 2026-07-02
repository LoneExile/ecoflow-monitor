// Package ecoflow implements the EcoFlow private (app-account) API + MQTT client
// used to stream live DELTA 3 telemetry. This path works without any developer
// IoT Open Platform whitelist; it authenticates with the app account email and
// password exactly as the mobile app does.
package ecoflow

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// APIClient performs login + MQTT-certificate retrieval against the EcoFlow app API.
type APIClient struct {
	APIHost string
	Email   string
	// Password is the plaintext app password; it is base64-encoded on the wire.
	Password string
	HTTP     *http.Client
}

// MQTTCredentials are the per-session broker credentials returned by /iot-auth/app/certification.
type MQTTCredentials struct {
	UserID   string
	Token    string
	Account  string
	Password string
	Host     string
	Port     int
}

type loginResponse struct {
	Code    string `json:"code"`
	Message string `json:"message"`
	Data    struct {
		Token string `json:"token"`
		User  struct {
			UserID string `json:"userId"`
			Name   string `json:"name"`
		} `json:"user"`
	} `json:"data"`
}

type certResponse struct {
	Code    string `json:"code"`
	Message string `json:"message"`
	Data    struct {
		CertificateAccount  string `json:"certificateAccount"`
		CertificatePassword string `json:"certificatePassword"`
		URL                 string `json:"url"`
		Port                string `json:"port"`
		Protocol            string `json:"protocol"`
	} `json:"data"`
}

func (c *APIClient) httpClient() *http.Client {
	if c.HTTP != nil {
		return c.HTTP
	}
	return &http.Client{Timeout: 20 * time.Second}
}

// Authenticate logs in and fetches MQTT credentials in one step.
func (c *APIClient) Authenticate(ctx context.Context) (*MQTTCredentials, error) {
	token, userID, name, err := c.login(ctx)
	if err != nil {
		return nil, err
	}
	_ = name
	return c.certificate(ctx, token, userID)
}

func (c *APIClient) login(ctx context.Context) (token, userID, name string, err error) {
	body := map[string]string{
		"email":    c.Email,
		"password": base64.StdEncoding.EncodeToString([]byte(c.Password)),
		"scene":    "IOT_APP",
		"userType": "ECOFLOW",
	}
	buf, _ := json.Marshal(body)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost,
		fmt.Sprintf("https://%s/auth/login", c.APIHost), strings.NewReader(string(buf)))
	if err != nil {
		return "", "", "", err
	}
	req.Header.Set("lang", "en_US")
	req.Header.Set("content-type", "application/json")

	resp, err := c.httpClient().Do(req)
	if err != nil {
		return "", "", "", fmt.Errorf("login request: %w", err)
	}
	defer resp.Body.Close()

	var lr loginResponse
	if err := json.NewDecoder(resp.Body).Decode(&lr); err != nil {
		return "", "", "", fmt.Errorf("decode login response: %w", err)
	}
	if !strings.EqualFold(lr.Message, "success") {
		return "", "", "", fmt.Errorf("login failed: code=%s message=%q (check EF_EMAIL/EF_PASSWORD; account 2FA blocks password login)", lr.Code, lr.Message)
	}
	if lr.Data.Token == "" || lr.Data.User.UserID == "" {
		return "", "", "", fmt.Errorf("login response missing token/userId")
	}
	return lr.Data.Token, lr.Data.User.UserID, lr.Data.User.Name, nil
}

func (c *APIClient) certificate(ctx context.Context, token, userID string) (*MQTTCredentials, error) {
	u := fmt.Sprintf("https://%s/iot-auth/app/certification?userId=%s", c.APIHost, url.QueryEscape(userID))
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("lang", "en_US")
	req.Header.Set("authorization", "Bearer "+token)
	req.Header.Set("content-type", "application/json")

	resp, err := c.httpClient().Do(req)
	if err != nil {
		return nil, fmt.Errorf("certification request: %w", err)
	}
	defer resp.Body.Close()

	var cr certResponse
	if err := json.NewDecoder(resp.Body).Decode(&cr); err != nil {
		return nil, fmt.Errorf("decode certification response: %w", err)
	}
	if !strings.EqualFold(cr.Message, "success") {
		return nil, fmt.Errorf("certification failed: code=%s message=%q", cr.Code, cr.Message)
	}
	host := cr.Data.URL
	if host == "" {
		host = "mqtt-e.ecoflow.com"
	}
	port := 8883
	if cr.Data.Port != "" {
		if p, err := strconv.Atoi(cr.Data.Port); err == nil {
			port = p
		}
	}
	return &MQTTCredentials{
		UserID:   userID,
		Token:    token,
		Account:  cr.Data.CertificateAccount,
		Password: cr.Data.CertificatePassword,
		Host:     host,
		Port:     port,
	}, nil
}
