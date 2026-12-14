package reporting

import (
	"encoding/json"
	"fmt"
	"strings"
)

var (
	reportFields = []string{"report_version", "strict_api", "name", "status", "started_at", "finished_at", "plan", "steps", "error"}
	planFields   = []string{"id", "type", "action", "description"}
	stepFields   = []string{"id", "type", "action", "description", "status", "error", "call", "api_failures", "expected", "actual", "observation_missing"}
	callFields   = []string{"seq", "at", "method", "params", "status", "response", "response_sent"}
)

// checkMetadata only visits the objects owned by the report format. The
// evidence values and unknown fields are scanned without decoding them.
func checkMetadata(decoder *json.Decoder, fields []string, location string) error {
	start, err := decoder.Token()
	if err != nil || start == nil {
		return err
	}
	if start != json.Delim('{') {
		return fmt.Errorf("%s: ожидается объект JSON", location)
	}
	seen := make(map[string]bool, len(fields))
	for decoder.More() {
		token, err := decoder.Token()
		if err != nil {
			return err
		}
		name := token.(string)
		field := metadataField(name, fields)
		if field != "" {
			if seen[field] {
				return fmt.Errorf("%s: повторное поле %q", location, name)
			}
			seen[field] = true
		}
		if err := checkMetadataValue(decoder, field); err != nil {
			return err
		}
	}
	_, err = decoder.Token()
	return err
}

func metadataField(name string, fields []string) string {
	for _, field := range fields {
		// encoding/json accepts case-insensitive matches for struct tags.
		if strings.EqualFold(name, field) {
			return field
		}
	}
	return ""
}

func checkMetadataValue(decoder *json.Decoder, field string) error {
	switch field {
	case "plan":
		return checkMetadataArray(decoder, planFields, field)
	case "steps":
		return checkMetadataArray(decoder, stepFields, field)
	case "api_failures":
		return checkMetadataArray(decoder, callFields, field)
	case "call":
		return checkMetadata(decoder, callFields, field)
	default:
		return decoder.Decode(new(discardJSON))
	}
}

func checkMetadataArray(decoder *json.Decoder, fields []string, name string) error {
	start, err := decoder.Token()
	if err != nil || start == nil {
		return err
	}
	if start != json.Delim('[') {
		return fmt.Errorf("%s: ожидается массив JSON", name)
	}
	for index := 0; decoder.More(); index++ {
		if err := checkMetadata(decoder, fields, fmt.Sprintf("%s[%d]", name, index)); err != nil {
			return err
		}
	}
	_, err = decoder.Token()
	return err
}

type discardJSON struct{}

func (*discardJSON) UnmarshalJSON([]byte) error {
	return nil
}
