// SPDX-License-Identifier: Apache-2.0

package amap

import (
	"context"
	"errors"
	"net/url"
	"strings"
	"unicode"
)

type SearchScope string

const (
	SearchScopeHotelCity  SearchScope = "HOTEL_CITY"
	SearchScopeNationwide SearchScope = "NATIONWIDE"
)

func setSearchCity(params url.Values, hotelCity, city string, scope SearchScope) {
	city = strings.TrimSpace(city)
	if city == "" && scope != SearchScopeNationwide {
		city = hotelCity
	}
	if city != "" {
		params.Set("city", city)
		params.Set("citylimit", "true")
	}
}

func placeRef(id string) string {
	if id == "" {
		return ""
	}
	return "POI:" + id
}

// A bare provider ID is accepted too: treating it as a keyword can return
// unrelated shops. A failed detail lookup must never fall back to text search.
func isBarePOIID(name string) bool {
	if len(name) != 10 || name[0] != 'B' {
		return false
	}
	for _, r := range name {
		if !(r >= 'A' && r <= 'Z') && !(r >= '0' && r <= '9') {
			return false
		}
	}
	return true
}

func (c Client) resolve(ctx context.Context, cfg Config, name, city string, scope SearchScope) ([]Place, error) {
	if name == "HOTEL" || name == cfg.HotelName {
		return []Place{{Name: cfg.HotelName, City: cfg.City, Location: cfg.Location, cityCode: cfg.City}}, nil
	}
	if isCityName(name, cfg.City) || isCityName(name, city) {
		return c.resolveCity(ctx, name)
	}
	params := url.Values{"keywords": {name}, "offset": {"5"}, "extensions": {"base"}}
	setSearchCity(params, cfg.City, city, scope)
	path := "/v3/place/text"
	isID := strings.HasPrefix(name, "POI:") || isBarePOIID(name)
	if isID {
		path = "/v3/place/detail"
		params = url.Values{"id": {strings.TrimPrefix(name, "POI:")}, "extensions": {"base"}}
	}
	doc, err := c.get(ctx, path, params)
	if err != nil {
		return nil, err
	}
	places, err := readPlaces(doc, 5)
	if err != nil {
		return nil, err
	}
	if isID {
		var selected []Place
		for _, p := range places {
			if p.ID == params.Get("id") {
				selected = append(selected, p)
			}
		}
		return selected, nil
	}
	return selectPlaces(places, name, cfg.City, city), nil
}

func isCityName(name, city string) bool {
	city = strings.TrimSpace(city)
	return city != "" && (name == city || name == strings.TrimSuffix(city, "市"))
}

func (c Client) resolveCity(ctx context.Context, name string) ([]Place, error) {
	doc, err := c.get(ctx, "/v3/geocode/geo", url.Values{"address": {name}, "city": {name}})
	if err != nil {
		return nil, err
	}
	rows, ok := doc["geocodes"].([]any)
	if !ok {
		return nil, errors.New("missing map geocodes")
	}
	var places []Place
	for _, raw := range rows {
		p := object(raw)
		level := text(p["level"])
		location := text(p["location"])
		if (level != "市" && level != "区县") || !ValidLocation(location) {
			continue
		}
		city := text(p["city"])
		if city == "" {
			city = name
		}
		places = append(places, Place{Name: text(p["formatted_address"]), City: city, District: text(p["district"]), Location: location, cityCode: city, IsApproximate: true})
		if len(places) == 5 {
			break
		}
	}
	return places, nil
}

// Prefer a uniquely matching facility over its entrances and parking lots.
// Distinct branches, terminals explicitly requested, and equal matches remain
// distinct; neither search ranking nor geographic proximity breaks a tie.
func selectPlaces(places []Place, name, hotelCity, city string) []Place {
	var exact, canonical, related []Place
	for _, p := range places {
		if p.Name == name {
			exact = append(exact, p)
		}
		prefixes := []string{hotelCity, city, p.City, p.District}
		want, got := normalizedPlaceName(name, prefixes), normalizedPlaceName(p.Name, prefixes)
		if want != "" && want == got {
			canonical = append(canonical, p)
		}
		if want != "" && strings.Contains(got, want) && !isUnrequestedSubplace(p.Name, name) {
			related = append(related, p)
		}
	}
	if len(exact) > 0 {
		return exact
	}
	if len(canonical) > 0 {
		return canonical
	}
	// Unknown aliases are clarified, never resolved to an unrelated fuzzy hit.
	if len(related) > 0 {
		return related
	}
	return nil
}

func isUnrequestedSubplace(candidate, requested string) bool {
	for _, term := range []string{"停车场", "入口", "出口", "出发", "到达", "航站楼", "地铁站", "公交站", "登机口", "售票处", "进站口", "出站口"} {
		if strings.Contains(candidate, term) && !strings.Contains(requested, term) {
			return true
		}
	}
	return false
}

func normalizedPlaceName(name string, prefixes []string) string {
	name = strings.ToLower(strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) || unicode.IsPunct(r) {
			return -1
		}
		return r
	}, name))
	for _, prefix := range prefixes {
		prefix = strings.TrimSpace(prefix)
		if prefix == "" {
			continue
		}
		name = strings.TrimPrefix(name, prefix)
		for _, suffix := range []string{"市", "县"} {
			if strings.HasSuffix(prefix, suffix) {
				name = strings.TrimPrefix(name, strings.TrimSuffix(prefix, suffix))
			}
		}
	}
	name = strings.ReplaceAll(name, "国际机场", "机场")
	for _, suffix := range []string{"风景名胜区", "旅游景区", "风景区", "景区"} {
		name = strings.TrimSuffix(name, suffix)
	}
	return name
}
