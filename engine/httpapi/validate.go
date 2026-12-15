package httpapi

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"sort"
	"strconv"
)

var currencyPattern = regexp.MustCompile(`^[A-Z0-9]{3,10}$`)

func validCurrency(c string) bool {
	return currencyPattern.MatchString(c)
}

func validUUID(s string) bool {
	if len(s) != 36 {
		return false
	}
	for i := 0; i < len(s); i++ {
		switch {
		case i == 8 || i == 13 || i == 18 || i == 23:
			if s[i] != '-' {
				return false
			}
		case (i < 8) || (i > 8 && i < 13) || (i > 13 && i < 18) || (i > 18 && i < 23) || i > 23:
			if s[i] < '0' || s[i] > 'f' {
				return false
			}
		}
	}
	return true
}

func newUUID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic(fmt.Sprintf("httpapi: crypto/rand unavailable: %v", err))
	}
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	dst := make([]byte, 32)
	hex.Encode(dst, b[:])
	return fmt.Sprintf("%s-%s-%s-%s-%s", dst[0:8], dst[8:12], dst[12:16], dst[16:20], dst[20:32])
}

func requestFingerprint(parts ...any) [sha256.Size]byte {
	buf := make([]byte, 0)
	for _, p := range parts {
		buf = append(buf, []byte(fmt.Sprintf("%v\x00", p))...)
	}
	sum := sha256.Sum256(buf)
	return sum
}

func parsePagination(q url.Values) (int, int, error) {
	size := 50
	if raw := q.Get("page_size"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 || n > 200 {
			return 0, 0, errors.New("page_size must be an integer between 1 and 200")
		}
		size = n
	}
	offset := 0
	if t := q.Get("page_token"); t != "" {
		n, err := strconv.Atoi(t)
		if err != nil || n < 0 {
			return 0, 0, errors.New("page_token must be a non-negative integer offset")
		}
		offset = n
	}
	return offset, size, nil
}

func paginate[T any](items []T, offset, size int) ([]T, string) {
	if offset >= len(items) {
		return []T{}, ""
	}
	end := offset + size
	if end > len(items) {
		end = len(items)
	}
	page := items[offset:end]
	next := ""
	if end < len(items) {
		next = strconv.Itoa(end)
	}
	return page, next
}

func sortWallets(items []Wallet) {
	sort.Slice(items, func(i, j int) bool {
		if items[i].AccountID != items[j].AccountID {
			return items[i].AccountID < items[j].AccountID
		}
		return items[i].Currency < items[j].Currency
	})
}
