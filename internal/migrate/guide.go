package migrate

import (
	"strings"

	"github.com/dualface/kander/v2/internal/config"
)

type GuideSection struct {
	Title string   `json:"title"`
	Items []string `json:"items"`
}

type GuideDocument struct {
	Title    string         `json:"title"`
	Sections []GuideSection `json:"sections"`
}

func BuildGuide() GuideDocument {
	return GuideDocument{
		Title: config.Text("migrate.guide_title"),
		Sections: []GuideSection{
			{
				Title: config.Text("migrate.guide_sec_changes"),
				Items: []string{
					config.Text("migrate.guide_change_arch"),
					config.Text("migrate.guide_change_init"),
					config.Text("migrate.guide_change_policy"),
					config.Text("migrate.guide_change_views"),
				},
			},
			{
				Title: config.Text("migrate.guide_sec_commands"),
				Items: []string{
					config.Text("migrate.guide_cmd_board"),
					config.Text("migrate.guide_cmd_web"),
					config.Text("migrate.guide_cmd_init"),
					config.Text("migrate.guide_cmd_migrate"),
					config.Text("migrate.guide_cmd_doctor"),
				},
			},
			{
				Title: config.Text("migrate.guide_sec_docs"),
				Items: []string{
					config.Text("migrate.guide_doc_upgrade"),
					config.Text("migrate.guide_doc_started"),
				},
			},
		},
	}
}

func FormatGuide(doc GuideDocument) string {
	var b strings.Builder
	b.WriteString(doc.Title)
	b.WriteString("\n")
	for _, section := range doc.Sections {
		b.WriteString("\n")
		b.WriteString(section.Title)
		b.WriteString("\n")
		for _, item := range section.Items {
			b.WriteString("  - ")
			b.WriteString(item)
			b.WriteString("\n")
		}
	}
	return strings.TrimRight(b.String(), "\n")
}
