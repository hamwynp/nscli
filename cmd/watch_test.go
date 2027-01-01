package cmd

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/hamwynp/nscli/internal/model"
)

func TestWatchTellsOnlyWhatIsNew(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	turn := 0
	var asked []int64
	var told []string
	_ = watch(ctx, time.Millisecond, func(after int64) ([]model.Event, int64, error) {
		asked = append(asked, after)
		turn++
		switch turn {
		case 1:
			return []model.Event{{Text: "old"}}, 7, nil
		case 2:
			return nil, 0, errors.New("the line is down")
		case 3:
			return []model.Event{{Text: "second"}, {Text: "first"}}, 9, nil
		case 4:
			return nil, 0, nil
		}
		cancel()
		return nil, 0, nil
	}, func(e model.Event) { told = append(told, e.Text) })
	if got := strings.Join(told, ","); got != "first,second" {
		t.Error("told:", got)
	}
	if asked[1] != 7 || asked[2] != 7 || asked[4] != 9 {
		t.Error("asked from:", asked)
	}
}
