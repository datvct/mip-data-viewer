package source

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	neturl "net/url"
	"os"
	"strconv"
	"strings"
)

type Member struct {
	Unit   string  `json:"unit"`
	URL    string  `json:"url"`
	Site   *string `json:"site"`
	Filter string  `json:"filter,omitempty"`
	Note   string  `json:"note,omitempty"`
}

type Group struct {
	Name    string   `json:"name"`
	Members []Member `json:"members"`
}

// Label = tên hiển thị tự đặt cho website chưa xếp nhóm (mục "labels" trong groups.json).
type Label struct {
	Unit string `json:"unit,omitempty"`
	URL  string `json:"url,omitempty"`
}

func (m Member) SiteName() string {
	if m.Site == nil {
		return ""
	}
	return *m.Site
}

type target struct{ site, filter, label string }

func (store *Store) loadLabels() map[string]Label {
	out := map[string]Label{}
	if b, err := os.ReadFile(store.groupsFile); err == nil {
		var g struct{ Labels map[string]Label }
		if json.Unmarshal(b, &g) == nil && g.Labels != nil {
			out = g.Labels
		}
	}
	return out
}

func (store *Store) Groups() ([]Group, error) {
	b, err := os.ReadFile(store.groupsFile)
	if err != nil {
		return nil, err
	}
	var g struct{ Groups []Group }
	return g.Groups, json.Unmarshal(b, &g)
}

func (store *Store) resolveScope(scope string) ([]target, error) {
	have := map[string]bool{}
	all := store.AvailableSites()
	for _, s := range all {
		have[s] = true
	}
	groups, err := store.Groups()
	if err != nil {
		return nil, err
	}
	switch {
	case strings.HasPrefix(scope, "site:"):
		s := scope[5:]
		if have[s] {
			return []target{{s, "", s}}, nil
		}
		return nil, nil
	case strings.HasPrefix(scope, "member:"):
		var gi, mi int
		if _, err := fmt.Sscanf(scope, "member:%d:%d", &gi, &mi); err != nil || gi >= len(groups) || mi >= len(groups[gi].Members) {
			return nil, errors.New("phạm vi không hợp lệ")
		}
		m := groups[gi].Members[mi]
		if have[m.SiteName()] {
			return []target{{m.SiteName(), m.Filter, m.Unit}}, nil
		}
		return nil, nil
	case strings.HasPrefix(scope, "group:"):
		gi, err := strconv.Atoi(scope[6:])
		if err != nil || gi >= len(groups) {
			return nil, errors.New("phạm vi không hợp lệ")
		}
		var out []target
		seen, full := map[string]bool{}, map[string]bool{}
		for _, m := range groups[gi].Members {
			k := m.SiteName() + "|" + m.Filter
			if have[m.SiteName()] && !seen[k] {
				seen[k] = true
				out = append(out, target{m.SiteName(), m.Filter, m.Unit})
				if m.Filter == "" {
					full[m.SiteName()] = true
				}
			}
		}
		res := out[:0]
		for _, t := range out {
			if !(t.filter != "" && full[t.site]) {
				res = append(res, t)
			}
		}
		return res, nil
	case scope == "ungrouped":
		grouped := map[string]bool{}
		for _, g := range groups {
			for _, m := range g.Members {
				grouped[m.SiteName()] = true
			}
		}
		var out []target
		for _, s := range all {
			if !grouped[s] {
				out = append(out, target{s, "", s})
			}
		}
		return out, nil
	}
	var out []target
	for _, s := range all {
		out = append(out, target{s, "", s})
	}
	return out, nil
}

// addToGroup thêm website vào nhóm ngành trong groups.json (giữ nguyên các phần khác của file).
// Nếu trong nhóm đã có đơn vị chưa có dữ liệu trùng tên miền thì gán vào đơn vị đó.
func (store *Store) AddToGroup(gi int, site, unit string) error {
	store.groupsMu.Lock()
	defer store.groupsMu.Unlock()
	b, err := os.ReadFile(store.groupsFile)
	if err != nil {
		return err
	}
	var doc map[string]json.RawMessage
	if err := json.Unmarshal(b, &doc); err != nil {
		return err
	}
	var groups []map[string]any
	if err := json.Unmarshal(doc["groups"], &groups); err != nil {
		return err
	}
	if gi >= len(groups) {
		return errors.New("không có nhóm này")
	}
	members, _ := groups[gi]["members"].([]any)
	bare := strings.TrimPrefix(site, "www.")
	for _, m := range members {
		mm, _ := m.(map[string]any)
		if mm["site"] == site {
			return nil // đã có
		}
	}
	// gán vào đơn vị "chưa cào" có sẵn nếu trùng tên miền hoặc trùng tên hiển thị
	for _, m := range members {
		mm, _ := m.(map[string]any)
		sameUnit := unit != "" && strings.EqualFold(strings.TrimSpace(fmt.Sprint(mm["unit"])), unit)
		if mm["site"] == nil && (strings.Contains(fmt.Sprint(mm["url"]), bare) || sameUnit) {
			mm["site"] = site
			if !strings.Contains(fmt.Sprint(mm["url"]), bare) {
				mm["note"] = "Dữ liệu được cào từ " + site
			}
			return store.saveGroups(doc, groups)
		}
	}
	if unit == "" {
		unit = site
	}
	groups[gi]["members"] = append(members, map[string]any{"unit": unit, "url": "https://" + site, "site": site})
	return store.saveGroups(doc, groups)
}

// renameScope đổi tên hiển thị (và đường dẫn website) của một nhóm, một đơn vị trong nhóm,
// hoặc một website chưa xếp nhóm (lưu ở mục "labels" của groups.json).
func (store *Store) RenameScope(scope, unit, url string) error {
	unit = strings.Join(strings.Fields(unit), " ")
	url = strings.TrimSpace(url)
	if unit == "" || len([]rune(unit)) > 120 {
		return errors.New("Tên phải có từ 1 đến 120 ký tự")
	}
	if url != "" {
		if !strings.Contains(url, "://") {
			url = "https://" + url
		}
		u, err := neturl.Parse(url)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || len(url) > 500 {
			return errors.New("Đường dẫn website không hợp lệ (vd: https://hoplongtech.com)")
		}
	}
	store.groupsMu.Lock()
	defer store.groupsMu.Unlock()
	b, err := os.ReadFile(store.groupsFile)
	if err != nil {
		return err
	}
	var doc map[string]json.RawMessage
	if err := json.Unmarshal(b, &doc); err != nil {
		return err
	}
	var groups []map[string]any
	if err := json.Unmarshal(doc["groups"], &groups); err != nil {
		return err
	}
	var gi, mi int
	switch {
	case strings.HasPrefix(scope, "member:"):
		if _, err := fmt.Sscanf(scope, "member:%d:%d", &gi, &mi); err != nil || gi < 0 || gi >= len(groups) {
			return errors.New("phạm vi không hợp lệ")
		}
		ms, _ := groups[gi]["members"].([]any)
		if mi < 0 || mi >= len(ms) {
			return errors.New("phạm vi không hợp lệ")
		}
		mm, _ := ms[mi].(map[string]any)
		mm["unit"] = unit
		if url != "" {
			mm["url"] = url
		}
	case strings.HasPrefix(scope, "group:"):
		if _, err := fmt.Sscanf(scope, "group:%d", &gi); err != nil || gi < 0 || gi >= len(groups) {
			return errors.New("phạm vi không hợp lệ")
		}
		groups[gi]["name"] = unit
	case strings.HasPrefix(scope, "site:"):
		site := scope[5:]
		known := false
		for _, s := range store.AvailableSites() {
			known = known || s == site
		}
		if !known {
			return errors.New("Không có website này")
		}
		labels := map[string]Label{}
		if raw, ok := doc["labels"]; ok {
			json.Unmarshal(raw, &labels)
		}
		l := labels[site]
		l.Unit = unit
		if url != "" {
			l.URL = url
		}
		labels[site] = l
		lb, _ := json.Marshal(labels)
		doc["labels"] = lb
	default:
		return errors.New("phạm vi không hợp lệ")
	}
	return store.saveGroups(doc, groups)
}

func (store *Store) saveGroups(doc map[string]json.RawMessage, groups []map[string]any) error {
	type member struct {
		Unit   any `json:"unit"`
		URL    any `json:"url"`
		Site   any `json:"site"`
		Filter any `json:"filter,omitempty"`
		Note   any `json:"note,omitempty"`
	}
	type group struct {
		Name    any      `json:"name"`
		Members []member `json:"members"`
	}
	var gs []group
	for _, g := range groups {
		ng := group{Name: g["name"]}
		ms, _ := g["members"].([]any)
		for _, m := range ms {
			mm, _ := m.(map[string]any)
			ng.Members = append(ng.Members, member{mm["unit"], mm["url"], mm["site"], mm["filter"], mm["note"]})
		}
		gs = append(gs, ng)
	}
	g, _ := json.Marshal(gs)
	doc["groups"] = g
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	// giữ "_help" ở đầu file cho dễ đọc
	type ordered struct {
		Help   json.RawMessage `json:"_help,omitempty"`
		Groups json.RawMessage `json:"groups"`
		Labels json.RawMessage `json:"labels,omitempty"`
	}
	if err := enc.Encode(ordered{doc["_help"], doc["groups"], doc["labels"]}); err != nil {
		return err
	}
	tmp := store.groupsFile + ".tmp"
	if err := os.WriteFile(tmp, buf.Bytes(), 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, store.groupsFile)
}
