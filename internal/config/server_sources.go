package config

// ServerURLSources holds the server.url of each configuration layer as written
// in its file, without merging: the scope file (config.json, or the file
// KANDER_CONFIG names) and the project overlay. A failed connection names both,
// so a user who changed one layer can see that the other one is in force.
type ServerURLSources struct {
	// ScopePath is the scope configuration file in force.
	ScopePath string
	// ScopeURL is its server.url; empty when the file or the key is missing.
	ScopeURL string
	// OverlayPath is the project overlay of the directory; empty when there is none.
	OverlayPath string
	// OverlayURL is the overlay's server.url; empty when the key is missing.
	OverlayURL string
}

// ReadServerURLSources reads the server.url of the scope file and of the
// project overlay that dir resolves to (the process working directory when
// empty).
func ReadServerURLSources(dir string) (ServerURLSources, error) {
	var s ServerURLSources
	path, err := ConfigPath()
	if err != nil {
		return s, err
	}
	s.ScopePath = path
	data, err := readConfigBytes(path)
	if err != nil {
		return s, configErrorfWrap(err, "config.failed_to_read_config", path, err.Error())
	}
	if data != nil {
		raw, err := decodeJSON(data)
		if err != nil {
			return s, configErrorfWrap(err, "config.failed_to_read_config", path, err.Error())
		}
		if obj, ok := asObject(raw); ok {
			s.ScopeURL = rawServerURL(obj)
		}
	}
	overlayPath, overlay, err := readOverlay(dir)
	if err != nil {
		return s, err
	}
	if overlay != nil {
		s.OverlayPath = overlayPath
		s.OverlayURL = rawServerURL(overlay)
	}
	return s, nil
}

// rawServerURL is the server.url string of a raw configuration document, empty
// when the key is missing or not a string.
func rawServerURL(doc map[string]any) string {
	server, ok := asObject(doc["server"])
	if !ok {
		return ""
	}
	url, _ := server["url"].(string)
	return url
}
