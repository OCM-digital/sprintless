package offsite

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/xml"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"
)

// S3 is a bucket in an object store that speaks S3: Amazon's, or one of the
// many that answer the same way. It is asked with the bucket in the path,
// which all of them take.
type S3 struct {
	Endpoint  string // such as https://fsn1.your-objectstorage.com
	Region    string // us-east-1 when the store does not care
	Bucket    string
	AccessKey string
	SecretKey string
	HTTP      *http.Client
	now       func() time.Time
}

// Object is something kept in the bucket.
type Object struct {
	Key      string
	Size     int64
	Modified time.Time
}

// Where says where the bucket is, for people.
func (s *S3) Where() string {
	u, err := url.Parse(s.Endpoint)
	if err != nil || u.Host == "" {
		return s.Bucket
	}
	return s.Bucket + " at " + u.Host
}

// Put keeps data under a key, in place of what was there.
func (s *S3) Put(key string, data []byte) error {
	_, err := s.do("PUT", key, nil, data)
	return err
}

// Get returns what is kept under a key.
func (s *S3) Get(key string) ([]byte, error) {
	return s.do("GET", key, nil, nil)
}

// Delete removes what is kept under a key.
func (s *S3) Delete(key string) error {
	_, err := s.do("DELETE", key, nil, nil)
	return err
}

// List returns what is kept under the keys that start with prefix, by key.
func (s *S3) List(prefix string) ([]Object, error) {
	var all []Object
	token := ""
	for {
		query := url.Values{"list-type": {"2"}, "prefix": {prefix}}
		if token != "" {
			query.Set("continuation-token", token)
		}
		body, err := s.do("GET", "", query, nil)
		if err != nil {
			return nil, err
		}
		var page struct {
			Contents []struct {
				Key          string
				Size         int64
				LastModified time.Time
			}
			IsTruncated           bool
			NextContinuationToken string
		}
		if err := xml.Unmarshal(body, &page); err != nil {
			return nil, fmt.Errorf("the object store answered with something that is not a list: %w", err)
		}
		for _, c := range page.Contents {
			all = append(all, Object{Key: c.Key, Size: c.Size, Modified: c.LastModified})
		}
		if !page.IsTruncated || page.NextContinuationToken == "" {
			break
		}
		token = page.NextContinuationToken
	}
	sort.Slice(all, func(i, j int) bool { return all[i].Key < all[j].Key })
	return all, nil
}

// do asks the store, signed the way S3 wants it (AWS Signature Version 4).
func (s *S3) do(method, key string, query url.Values, body []byte) ([]byte, error) {
	endpoint, err := url.Parse(strings.TrimRight(s.Endpoint, "/"))
	if err != nil || endpoint.Host == "" {
		return nil, fmt.Errorf("the address of the object store, %q, is not one: it is written as https://host", s.Endpoint)
	}
	region := s.Region
	if region == "" {
		region = "us-east-1"
	}
	now := time.Now
	if s.now != nil {
		now = s.now
	}
	at := now().UTC()
	stamp, day := at.Format("20060102T150405Z"), at.Format("20060102")
	path := escape(endpoint.Path+"/"+s.Bucket, true)
	if key != "" {
		path += "/" + escape(key, true)
	}
	// Go writes a query the way S3 signs it, but for the space.
	asked := strings.ReplaceAll(query.Encode(), "+", "%20")
	sum := sha256.Sum256(body)
	payload := hex.EncodeToString(sum[:])
	headers := "host:" + endpoint.Host + "\nx-amz-content-sha256:" + payload + "\nx-amz-date:" + stamp + "\n"
	const signed = "host;x-amz-content-sha256;x-amz-date"
	request := sha256.Sum256([]byte(strings.Join([]string{method, path, asked, headers, signed, payload}, "\n")))
	scope := day + "/" + region + "/s3/aws4_request"
	toSign := "AWS4-HMAC-SHA256\n" + stamp + "\n" + scope + "\n" + hex.EncodeToString(request[:])
	mac := func(key []byte, text string) []byte {
		h := hmac.New(sha256.New, key)
		h.Write([]byte(text))
		return h.Sum(nil)
	}
	signature := hex.EncodeToString(mac(mac(mac(mac(mac([]byte("AWS4"+s.SecretKey), day), region), "s3"), "aws4_request"), toSign))

	address := endpoint.Scheme + "://" + endpoint.Host + path
	if asked != "" {
		address += "?" + asked
	}
	req, err := http.NewRequest(method, address, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	// As it was signed, not as Go would write it again.
	req.URL.Opaque = "//" + endpoint.Host + path
	req.Header.Set("x-amz-date", stamp)
	req.Header.Set("x-amz-content-sha256", payload)
	req.Header.Set("Authorization", "AWS4-HMAC-SHA256 Credential="+s.AccessKey+"/"+scope+", SignedHeaders="+signed+", Signature="+signature)
	client := s.HTTP
	if client == nil {
		client = &http.Client{Timeout: 5 * time.Minute}
	}
	res, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("the object store could not be reached: %w", err)
	}
	defer res.Body.Close()
	answer, err := io.ReadAll(res.Body)
	if err != nil {
		return nil, fmt.Errorf("the object store stopped answering halfway: %w", err)
	}
	if res.StatusCode >= 300 {
		var said struct{ Code, Message string }
		xml.Unmarshal(answer, &said)
		why := strings.TrimSpace(said.Code + " " + said.Message)
		if why == "" {
			why = res.Status
		}
		return nil, fmt.Errorf("the object store said no to %s %s: %s", method, strings.TrimPrefix(path, "/"), why)
	}
	return answer, nil
}

// escape writes a path the way S3 signs it: everything but letters, digits
// and -._~ as %XX, and the slashes kept.
func escape(path string, slashes bool) string {
	var b strings.Builder
	for i := 0; i < len(path); i++ {
		c := path[i]
		switch {
		case c >= 'A' && c <= 'Z', c >= 'a' && c <= 'z', c >= '0' && c <= '9', c == '-', c == '.', c == '_', c == '~', c == '/' && slashes:
			b.WriteByte(c)
		default:
			fmt.Fprintf(&b, "%%%02X", c)
		}
	}
	return b.String()
}
