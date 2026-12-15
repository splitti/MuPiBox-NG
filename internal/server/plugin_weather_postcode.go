package server

import (
	"bufio"
	"bytes"
	"compress/gzip"
	_ "embed"
	"errors"
	"regexp"
	"strconv"
	"strings"
)

// Public, approximate GeoNames DE postal code centroids (CC BY 4.0).
// The compressed source is embedded: no extra network service or device data.
//
//go:embed weatherdata/de-postcodes.tsv.gz
var germanPostalCodes []byte

var weatherNumericPostcode = regexp.MustCompile(`^[0-9]+$`)
var weatherGermanPostcode = regexp.MustCompile(`^[0-9]{5}$`)

func weatherLookupGermanPostcode(code string) (weatherLocation, bool, error) {
	if !weatherGermanPostcode.MatchString(code) {
		return weatherLocation{}, false, nil
	}
	reader, err := gzip.NewReader(bytes.NewReader(germanPostalCodes))
	if err != nil {
		return weatherLocation{}, false, errors.New("postal lookup unavailable")
	}
	defer reader.Close()
	scanner := bufio.NewScanner(reader)
	for scanner.Scan() {
		cols := strings.Split(scanner.Text(), "\t")
		if len(cols) != 5 {
			return weatherLocation{}, false, errors.New("postal lookup unavailable")
		}
		if cols[0] > code {
			break
		}
		if cols[0] != code {
			continue
		}
		lat, latErr := strconv.ParseFloat(cols[3], 64)
		lon, lonErr := strconv.ParseFloat(cols[4], 64)
		if latErr != nil || lonErr != nil || lat < 47 || lat > 56 || lon < 5 || lon > 16 {
			return weatherLocation{}, false, errors.New("postal lookup unavailable")
		}
		return weatherLocation{Name: code + " " + cols[1], Admin1: cols[2], Country: "Germany", Latitude: lat, Longitude: lon}, true, nil
	}
	if scanner.Err() != nil {
		return weatherLocation{}, false, errors.New("postal lookup unavailable")
	}
	return weatherLocation{}, false, nil
}
