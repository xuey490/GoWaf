package guard

import (
	"encoding/json"
	"time"
)

func jsonMarshalImpl(v any) ([]byte, error) { return json.Marshal(v) }

func timeNow() time.Time { return time.Unix(1767000000, 0) }

func timeMinute() time.Duration { return time.Minute }
