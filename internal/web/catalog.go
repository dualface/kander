package web

import "github.com/dualface/kander/v2/internal/i18n"

var catalogTopics = []string{"web", "actions"}

func loadCatalog(lang string) (map[string]string, error) {
	merged := map[string]string{}
	for _, topic := range catalogTopics {
		messages, err := i18n.Messages(topic, lang)
		if err != nil {
			return nil, err
		}
		for key, value := range messages {
			merged[key] = value
		}
	}
	return merged, nil
}
