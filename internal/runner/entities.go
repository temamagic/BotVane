package runner

import (
	"encoding/json"
	"unicode/utf16"
)

func (s Step) needsAdapter() bool {
	return s.Type == "my_chat_member" || len(s.Entities) > 0
}

// Telegram offsets refer to UTF-16 code units, including both halves of a surrogate pair.
func parseEntities(step *Step, fields yamlFields, variables *scenarioVariables) error {
	data, err := parseJSON(fields.values["entities"], fields.path+".entities", variables)
	if err != nil {
		return err
	}
	raw, err := json.Marshal(data)
	if err != nil {
		return err
	}
	if err = json.Unmarshal(raw, &step.Entities); err != nil || len(step.Entities) == 0 {
		return fields.fieldError("entities", "ожидается непустой список разметки")
	}
	boundaries := map[int64]bool{0: true}
	var size int64
	for _, ch := range step.Text {
		size += int64(utf16.RuneLen(ch))
		boundaries[size] = true
	}
	for i, e := range step.Entities {
		if e.Offset < 0 || e.Length < 1 || e.Length > size-e.Offset || !boundaries[e.Offset] || !boundaries[e.Offset+e.Length] {
			return fields.fieldError("entities", "элемент %d выходит за границы текста или разрывает символ UTF-16", i+1)
		}
		if (e.Type == "custom_emoji") != (e.CustomEmojiID != "") || (e.Type == "text_link") != (e.URL != "") {
			return fields.fieldError("entities", "элемент %d требует соответствия custom_emoji_id или url типу разметки", i+1)
		}
	}
	return nil
}
