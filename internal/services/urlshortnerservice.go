package services

import (
	"context"
	"errors"
	"fmt"
	gen "shortly/gen/proto"
	"shortly/helpers"
	"shortly/internal/generator"
	"shortly/internal/repository"
	"shortly/internal/server"
	"shortly/models"
	"time"

	grpcGen "shortly/gen/proto"

	"github.com/gocql/gocql"
	"go.uber.org/zap"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"
)

type UrlShortnerService struct {
	grpcGen.UnimplementedUrlShortnerServiceServer
	session   *gocql.Session
	txtlyRepo repository.TxtlyRepository
	log       *zap.Logger
	SlugGen   *generator.SlugGenerator
}

func NewUrlShortnerService(session *gocql.Session, zapLog *zap.Logger, slugGen *generator.SlugGenerator) *UrlShortnerService {
	return &UrlShortnerService{
		session:   session,
		txtlyRepo: repository.NewScyllaTxtlyRepository(session),
		log:       zapLog,
		SlugGen:   slugGen,
	}
}

func (s *UrlShortnerService) requestLogger(ctx context.Context, method string) *zap.Logger {
	return s.log.With(
		zap.String("request_id", server.RequestIDFromContext(ctx)),
		zap.String("method", method),
	)
}

func (s *UrlShortnerService) CreateShortUrl(ctx context.Context, req *gen.CreateUrlRequest) (resp *gen.CreateUrlResponse, err error) {
	start := time.Now()
	defer func() {
		ch := int32(-1)
		if req != nil {
			ch = req.GetChannel()
		}
		observeCreate(ch, status.Code(err), time.Since(start))
	}()

	logger := s.requestLogger(ctx, "CreateShortUrl")

	shortUrlPayload := models.ShortUrl{
		LongUrl:   req.LongUrl,
		Channel:   int(req.Channel),
		IsAdvc:    int(req.IsAdvc),
		CompanyId: req.CompanyId,
		Domain:    req.Domain,
		Title:     req.Title,
		Callback:  req.Callback,
	}

	if req.Slug != "" {
		shortUrlPayload.Slug = req.Slug
	} else {
		value, err := s.SlugGen.GenerateSlug(int(req.Channel))
		if err != nil {
			logger.Error("failed to create short url", zap.Int32("channel", req.Channel), zap.Error(err))
			return nil, status.Errorf(codes.Internal, "failed to generate slug")
		}
		shortUrlPayload.Slug = value
	}

	shortUrl, err := s.txtlyRepo.CreateShortURL(ctx, shortUrlPayload)
	if err != nil {
		logger.Error("failed to create short url", zap.Error(err))
		if isWriteTimeout(err) {
			return nil, status.Errorf(codes.Unavailable, "write timed out, retry later")
		}
		return nil, status.Errorf(codes.Internal, "failed to create short url")
	}

	return &gen.CreateUrlResponse{
		ShortUrl: fmt.Sprintf("http://%s/%s", helpers.GetEnv("SHORTLY_DOMAIN"), shortUrl.Slug),
	}, nil
}

func (s *UrlShortnerService) ListCompanyShortUrls(ctx context.Context, req *gen.ListCompanyUrlsRequest) (*gen.ListCompanyUrlsResponse, error) {
	logger := s.requestLogger(ctx, "ListCompanyShortUrls")

	filter := models.CompanyUrlFilter{
		CompanyId: req.GetCompanyId(),
		PageSize:  int(req.GetPageSize()),
		PageToken: req.GetPageToken(),
	}
	var err error
	if filter.Created, err = timeRangeFromProto("created", req.GetCreated()); err != nil {
		return nil, err
	}
	if filter.Expiry, err = timeRangeFromProto("expiry", req.GetExpiry()); err != nil {
		return nil, err
	}

	page, err := s.txtlyRepo.ListCompanyURLs(ctx, filter)
	if err != nil {
		if errors.Is(err, repository.ErrInvalidFilter) {
			return nil, status.Error(codes.InvalidArgument, err.Error())
		}
		logger.Error("failed to list short urls", zap.String("company_id", filter.CompanyId), zap.Error(err))
		if isWriteTimeout(err) {
			return nil, status.Errorf(codes.Unavailable, "read timed out, retry later")
		}
		return nil, status.Errorf(codes.Internal, "failed to list short urls")
	}

	domain := helpers.GetEnv("SHORTLY_DOMAIN")
	urls := make([]*gen.CompanyShortUrl, 0, len(page.Urls))
	for _, u := range page.Urls {
		urls = append(urls, &gen.CompanyShortUrl{
			Slug:      u.Slug,
			ShortUrl:  fmt.Sprintf("http://%s/%s", domain, u.Slug),
			LongUrl:   u.LongUrl,
			Title:     u.Title,
			Domain:    u.Domain,
			Channel:   int32(u.Channel),
			IsAdvc:    int32(u.Advanced),
			Callback:  u.Callback,
			CreatedAt: timestamppb.New(u.CreatedAt),
			ExpiryAt:  timestamppb.New(u.ExpiryAt),
		})
	}

	return &gen.ListCompanyUrlsResponse{Urls: urls, NextPageToken: page.NextPageToken}, nil
}

// timeRangeFromProto returns nil for an absent range and InvalidArgument for a
// range missing a bound or with invalid timestamps.
func timeRangeFromProto(name string, r *gen.TimeRange) (*models.TimeRange, error) {
	if r == nil {
		return nil, nil
	}
	if r.GetFrom() == nil || r.GetTo() == nil {
		return nil, status.Errorf(codes.InvalidArgument, "%s needs both from and to", name)
	}
	if err := r.GetFrom().CheckValid(); err != nil {
		return nil, status.Errorf(codes.InvalidArgument, "%s.from: %v", name, err)
	}
	if err := r.GetTo().CheckValid(); err != nil {
		return nil, status.Errorf(codes.InvalidArgument, "%s.to: %v", name, err)
	}
	return &models.TimeRange{From: r.GetFrom().AsTime(), To: r.GetTo().AsTime()}, nil
}

// isWriteTimeout reports whether a Scylla write failed because the request
// deadline passed or the server did not answer within the driver timeout.
func isWriteTimeout(err error) bool {
	return errors.Is(err, context.DeadlineExceeded) || errors.Is(err, gocql.ErrTimeoutNoResponse)
}
