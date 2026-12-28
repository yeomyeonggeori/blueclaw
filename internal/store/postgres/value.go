package postgres

import "github.com/yeomyeonggeori/blueclaw/internal/store/sealing"

func emptyStringAsNil(value string) any {
	return emptyTextAsNil(value)
}

func emptyTextAsNil[Value string | sealing.Text](value Value) any {
	if value == "" {
		return nil
	}
	return value
}
