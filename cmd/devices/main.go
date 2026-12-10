package main

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/tunnels-is/tunnels/types"
)

const (
	defaultDevicePageSize = 1000
	maxListedDevices      = 1000000
)

func main() {
	apiKey := flag.String("apiKey", os.Getenv("TUNNELS_ADMIN_API_KEY"), "admin API key sent as X-API-KEY")
	controllerURL := flag.String("url", "", "controller base URL, for example https://api.tunnels.is")
	flag.Parse()

	if err := run(*apiKey, *controllerURL, nil, os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(apiKey, controllerURL string, client *http.Client, out io.Writer) error {
	apiKey = strings.TrimSpace(apiKey)
	if apiKey == "" || strings.TrimSpace(controllerURL) == "" {
		return fmt.Errorf("url and apiKey are required")
	}
	base, err := resolveControllerBase(controllerURL)
	if err != nil {
		return err
	}
	devices, err := listDevices(client, base, apiKey, defaultDevicePageSize)
	if err != nil {
		return err
	}
	if out == nil {
		out = os.Stdout
	}
	enc := json.NewEncoder(out)
	enc.SetIndent("", "  ")
	return enc.Encode(devices)
}

func listDevices(client *http.Client, base, apiKey string, pageSize int) ([]*types.Device, error) {
	if pageSize <= 0 {
		pageSize = defaultDevicePageSize
	}
	if client == nil {
		client = &http.Client{Timeout: 30 * time.Second}
	}
	all := make([]*types.Device, 0)
	for offset := 0; ; {
		page, err := fetchDevicePage(client, base, apiKey, pageSize, offset)
		if err != nil {
			return nil, err
		}
		all = append(all, page...)
		if len(page) < pageSize {
			return all, nil
		}
		offset += len(page)
		if offset > maxListedDevices {
			return nil, fmt.Errorf("device list exceeded %d records", maxListedDevices)
		}
	}
}

type errorResponse struct {
	Error string `json:"Error"`
}

func fetchDevicePage(client *http.Client, base, apiKey string, limit, offset int) ([]*types.Device, error) {
	body, err := json.Marshal(map[string]int{
		"Limit":  limit,
		"Offset": offset,
	})
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequest(http.MethodPost, base+"/ui/device/list", bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-API-KEY", apiKey)

	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		var er errorResponse
		_ = json.Unmarshal(raw, &er)
		if er.Error == "" {
			er.Error = resp.Status
		}
		return nil, fmt.Errorf("list devices: %s", er.Error)
	}
	var page []*types.Device
	if err := json.Unmarshal(raw, &page); err != nil {
		return nil, fmt.Errorf("decode device list: %w", err)
	}
	if page == nil {
		page = []*types.Device{}
	}
	return page, nil
}

func resolveControllerBase(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", fmt.Errorf("controller url is required")
	}
	u, err := url.Parse(raw)
	if err != nil {
		return "", fmt.Errorf("controller url: %w", err)
	}
	if !strings.EqualFold(u.Scheme, "https") || u.Host == "" {
		return "", fmt.Errorf("controller url must be https://host[:port]")
	}
	if u.User != nil {
		return "", fmt.Errorf("controller url must not include user info")
	}
	if u.RawQuery != "" || u.Fragment != "" {
		return "", fmt.Errorf("controller url must not include a query or fragment")
	}
	if path := strings.Trim(u.EscapedPath(), "/"); path != "" {
		return "", fmt.Errorf("controller url must not include a path")
	}
	return "https://" + u.Host, nil
}
