package journal

import (
	"regexp"
	"strings"

	"github.com/MekCraftLi/Mek-Everyday-Keeper.Service/internal/model"
)

var keeperURIRegex = regexp.MustCompile(`keeper://(asset|screenshot|event|window_event|session|app|entity)/([A-Za-z0-9._:@\-]+)`)

// ExtractLinks parses keeper:// URIs from Markdown text into deduplicated EntityLinks.
func ExtractLinks(sourceType, sourceID, bodyMD string) []model.EntityLink {
	matches := keeperURIRegex.FindAllStringSubmatch(bodyMD, -1)
	if len(matches) == 0 {
		return nil
	}

	seen := make(map[string]struct{}, len(matches))
	links := make([]model.EntityLink, 0, len(matches))
	for _, m := range matches {
		targetType := normalizeTargetType(m[1])
		targetID := strings.TrimRight(m[2], ".,;:!?")
		if targetID == "" {
			continue
		}
		key := targetType + ":" + targetID
		if _, dup := seen[key]; dup {
			continue
		}
		seen[key] = struct{}{}
		links = append(links, model.EntityLink{
			SourceType: sourceType,
			SourceID:   sourceID,
			TargetType: targetType,
			TargetID:   targetID,
		})
	}
	return links
}

func normalizeTargetType(raw string) string {
	switch strings.ToLower(raw) {
	case "screenshot":
		return "asset"
	case "event":
		return "window_event"
	default:
		return strings.ToLower(raw)
	}
}
