package prospect

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/raystack/frontier/core/audit"
	"github.com/raystack/salt/rql"
)

const auditTargetType = "prospect"

type Service struct {
	repository Repository
	config     Config
}

func NewService(repository Repository, config Config) *Service {
	return &Service{repository: repository, config: config}
}

func (s *Service) Get(ctx context.Context, prospectId string) (Prospect, error) {
	return s.repository.Get(ctx, prospectId)
}

func (s *Service) Delete(ctx context.Context, prospectId string) error {
	return s.repository.Delete(ctx, prospectId)
}

func (s *Service) Create(ctx context.Context, prospect Prospect) (Prospect, error) {
	return s.create(ctx, prospect, 0)
}

func (s *Service) CreateUnlessRecent(ctx context.Context, prospect Prospect) (Prospect, error) {
	return s.create(ctx, prospect, s.config.RepeatWindow)
}

func (s *Service) create(ctx context.Context, prospect Prospect, window time.Duration) (Prospect, error) {
	created, err := s.repository.Create(ctx, Prospect{
		Name:     prospect.Name,
		Email:    strings.ToLower(prospect.Email),
		Verified: prospect.Verified,
		Phone:    prospect.Phone,
		Activity: prospect.Activity,
		Status:   prospect.Status,
		Source:   prospect.Source,
		UserID:   prospect.UserID,
		OrgID:    prospect.OrgID,
		Metadata: prospect.Metadata,
	}, window)
	if err != nil {
		return Prospect{}, err
	}
	logCreated(ctx, created)
	return created, nil
}

func logCreated(ctx context.Context, prospect Prospect) {
	event := audit.ProspectCreatedEvent
	if prospect.UserID != "" {
		event = audit.UserProspectCreatedEvent
	}
	target := audit.Target{ID: prospect.ID, Type: auditTargetType, Name: prospect.Email}
	if err := audit.GetAuditor(context.WithoutCancel(ctx), prospect.OrgID).LogWithAttrs(event, target, eventAttrs(prospect)); err != nil {
		slog.WarnContext(ctx, "failed to write audit log", "error", err, "event", event, "prospect_id", prospect.ID)
	}
}

func eventAttrs(prospect Prospect) map[string]string {
	attrs := map[string]string{
		"email":    prospect.Email,
		"name":     prospect.Name,
		"phone":    prospect.Phone,
		"activity": prospect.Activity,
		"source":   prospect.Source,
		"status":   prospect.Status.String(),
		"user_id":  prospect.UserID,
		"org_id":   prospect.OrgID,
	}
	for key, value := range prospect.Metadata {
		attrs["metadata."+key] = attrValue(value)
	}
	return attrs
}

func attrValue(value any) string {
	if text, ok := value.(string); ok {
		return text
	}
	encoded, err := json.Marshal(value)
	if err != nil {
		return fmt.Sprint(value)
	}
	return string(encoded)
}

func (s *Service) List(ctx context.Context, query *rql.Query) (ListProspects, error) {
	return s.repository.List(ctx, query)
}

func (s *Service) Update(ctx context.Context, prospect Prospect) (Prospect, error) {
	return s.repository.Update(ctx, Prospect{
		ID:       prospect.ID,
		Name:     prospect.Name,
		Email:    strings.ToLower(prospect.Email),
		Phone:    prospect.Phone,
		Activity: prospect.Activity,
		Status:   prospect.Status,
		Source:   prospect.Source,
		Verified: prospect.Verified,
		Metadata: prospect.Metadata,
	})
}
