// Package project owns Video project values and application use cases.
package project

import (
	"context"
	_ "embed"
	"encoding/json"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/jsonio"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/textutil"
	"slices"
	"unicode/utf8"
)

type Project struct {
	ID                string  `json:"id"`
	Title             string  `json:"title"`
	Status            string  `json:"status"`
	Revision          int64   `json:"revision"`
	Created           string  `json:"createdAt"`
	Updated           string  `json:"updatedAt"`
	SourceApplication *string `json:"sourceApplication"`
	SourceProject     *string `json:"sourceProjectId"`
	SourceRevision    *int64  `json:"sourceRevision"`
	Compiler          *string `json:"sourceCompilerVersion"`
	Preview           any     `json:"preview"`
}
type CreateInput struct {
	Title string `json:"title"`
}
type PatchInput struct {
	Expected *jsonio.Integer64 `json:"expectedRevision"`
	Title    *string           `json:"title"`
	Status   *string           `json:"status"`
}
type Timeline struct {
	ProjectID string          `json:"projectId"`
	Revision  int64           `json:"revision"`
	Document  json.RawMessage `json:"document"`
	Updated   string          `json:"updatedAt"`
}

//go:embed default-timeline.json
var defaultTimeline []byte

func DefaultTimeline() json.RawMessage { return append(json.RawMessage{}, defaultTimeline...) }
func CleanTitle(value string) (string, error) {
	if utf8.RuneCountInString(value) < 1 || utf8.RuneCountInString(value) > 120 || textutil.Trim(value) == "" {
		return "", fault.New(422, "validation_error", "项目名称不能为空或超过120个字符")
	}
	return textutil.Trim(value), nil
}

type Repository interface {
	List(context.Context, string) ([]Project, error)
	Get(context.Context, string, string) (Project, error)
	Create(context.Context, string, string, CreateInput, func(context.Context) error) (Project, error)
	Patch(context.Context, string, string, PatchInput, func(context.Context) error) (Project, error)
	Timeline(context.Context, string, string) (Timeline, error)
}
type Service struct{ Repository Repository }

func (s Service) Create(ctx context.Context, owner, request string, input CreateInput, fresh func(context.Context) error) (Project, error) {
	name, err := CleanTitle(input.Title)
	if err != nil {
		return Project{}, err
	}
	input.Title = name
	return s.Repository.Create(ctx, owner, request, input, fresh)
}
func (s Service) Patch(ctx context.Context, owner, id string, input PatchInput, fresh func(context.Context) error) (Project, error) {
	if input.Expected == nil || *input.Expected < 0 || (input.Title == nil && input.Status == nil) {
		return Project{}, fault.New(422, "validation_error", "需要项目版本和修改字段")
	}
	if input.Title != nil {
		value, err := CleanTitle(*input.Title)
		if err != nil {
			return Project{}, err
		}
		input.Title = &value
	}
	if input.Status != nil && !slices.Contains([]string{"draft", "completed"}, *input.Status) {
		return Project{}, fault.New(422, "validation_error", "项目状态无效")
	}
	return s.Repository.Patch(ctx, owner, id, input, fresh)
}
