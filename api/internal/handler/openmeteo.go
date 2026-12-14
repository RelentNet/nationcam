package handler

import (
	"errors"
	"net/url"
	"strings"
	"sync/atomic"
)

// Open-Meteo's free API is for non-commercial use only. With a commercial
// key (OPEN_METEO_API_KEY, the same one the weather recorder uses) every
// Open-Meteo call the weather and conditions handlers make goes to the
// customer host of the same API, `customer-` + the free host, with
// `apikey=` added. Without one the URLs are exactly what they always were.
//
// The key is a secret: it is only ever in the request URL. Every error
// fetchJSON returns names the URL with the key replaced (redactURL), so it
// cannot reach a log line, an error body, a cache key or a response.

var openMeteoKey atomic.Pointer[string]

// SetOpenMeteoKey sets the commercial key; "" (the default) means the free
// hosts. Called once at boot. Never logs the key.
func SetOpenMeteoKey(key string) {
	key = strings.TrimSpace(key)
	openMeteoKey.Store(&key)
}

func currentOpenMeteoKey() string {
	if k := openMeteoKey.Load(); k != nil {
		return *k
	}
	return ""
}

// openMeteoURL is the URL of an Open-Meteo call: host is the free API's
// host (api.open-meteo.com, air-quality-api.open-meteo.com,
// marine-api.open-meteo.com), path its path.
func openMeteoURL(host, path string, q url.Values) string {
	key := currentOpenMeteoKey()
	if key == "" {
		return "https://" + host + path + "?" + q.Encode()
	}
	withKey := make(url.Values, len(q)+1)
	for k, v := range q {
		withKey[k] = v
	}
	withKey.Set("apikey", key)
	return "https://customer-" + host + path + "?" + withKey.Encode()
}

// redactURL is rawURL with the value of any apikey parameter replaced, for
// error messages. A URL without one is returned unchanged.
func redactURL(rawURL string) string {
	u, err := url.Parse(rawURL)
	if err != nil {
		if key := currentOpenMeteoKey(); key != "" {
			return strings.ReplaceAll(rawURL, key, "REDACTED")
		}
		return rawURL
	}
	q := u.Query()
	if !q.Has("apikey") {
		return rawURL
	}
	q.Set("apikey", "REDACTED")
	u.RawQuery = q.Encode()
	return u.String()
}

// redactErr keeps an error's type but drops the key from a *url.Error's URL.
func redactErr(err error, rawURL string) error {
	var ue *url.Error
	if errors.As(err, &ue) {
		ue.URL = redactURL(rawURL)
	}
	return err
}
