// Package grpcapi is the gRPC adapter. It reuses the same services as the REST API.
package grpcapi

import (
	"context"
	"errors"
	"log"
	"runtime/debug"
	"strings"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/pichead/backend-challenge/internal/adapter/grpcapi/userpb"
	"github.com/pichead/backend-challenge/internal/domain"
	"github.com/pichead/backend-challenge/internal/service"
)

const maxRecvMsgSize = 64 * 1024 // same cap as the REST body limit

// UserService is what this adapter needs from the user use cases.
type UserService interface {
	Register(ctx context.Context, in service.RegisterInput) (domain.User, error)
	Get(ctx context.Context, id string) (domain.User, error)
}

// TokenVerifier checks an access token and returns the user ID inside it.
type TokenVerifier interface {
	VerifyAccessToken(token string) (string, error)
}

// NewServer builds a gRPC server with the UserService registered. Every call
// passes through logging, panic recovery and token checks (in that order).
func NewServer(users UserService, tokens TokenVerifier, logger *log.Logger) *grpc.Server {
	if logger == nil {
		logger = log.Default()
	}
	srv := grpc.NewServer(
		grpc.MaxRecvMsgSize(maxRecvMsgSize),
		grpc.ChainUnaryInterceptor(
			loggingInterceptor(logger),
			recoveryInterceptor(logger),
			authInterceptor(tokens),
		),
	)
	userpb.RegisterUserServiceServer(srv, &userServer{users: users})
	return srv
}

type userServer struct {
	userpb.UnimplementedUserServiceServer
	users UserService
}

func (s *userServer) CreateUser(ctx context.Context, req *userpb.CreateUserRequest) (*userpb.User, error) {
	u, err := s.users.Register(ctx, service.RegisterInput{Name: req.GetName(), Email: req.GetEmail(), Password: req.GetPassword()})
	if err != nil {
		return nil, toStatus(err)
	}
	return toProto(u), nil
}

func (s *userServer) GetUser(ctx context.Context, req *userpb.GetUserRequest) (*userpb.User, error) {
	u, err := s.users.Get(ctx, req.GetId())
	if err != nil {
		return nil, toStatus(err)
	}
	return toProto(u), nil
}

func toProto(u domain.User) *userpb.User {
	return &userpb.User{Id: u.ID, Name: u.Name, Email: u.Email, CreatedAt: timestamppb.New(u.CreatedAt)}
}

// toStatus maps domain errors to gRPC codes. Anything unexpected becomes a
// generic INTERNAL, so internal details never reach the client.
func toStatus(err error) error {
	var val *domain.ValidationError
	switch {
	case errors.As(err, &val):
		return status.Error(codes.InvalidArgument, val.Error())
	case errors.Is(err, domain.ErrEmailTaken):
		return status.Error(codes.AlreadyExists, domain.ErrEmailTaken.Error())
	case errors.Is(err, domain.ErrNotFound):
		return status.Error(codes.NotFound, "resource not found")
	}
	log.Printf("grpc: internal error: %v", err)
	return status.Error(codes.Internal, "internal server error")
}

// authInterceptor requires "authorization: Bearer <access token>" metadata.
func authInterceptor(tokens TokenVerifier) grpc.UnaryServerInterceptor {
	return func(ctx context.Context, req any, _ *grpc.UnaryServerInfo, next grpc.UnaryHandler) (any, error) {
		md, _ := metadata.FromIncomingContext(ctx)
		values := md.Get("authorization")
		if len(values) == 0 {
			return nil, status.Error(codes.Unauthenticated, "missing authorization metadata: Bearer <token>")
		}
		scheme, token, found := strings.Cut(values[0], " ")
		token = strings.TrimSpace(token)
		if !found || !strings.EqualFold(scheme, "Bearer") || token == "" {
			return nil, status.Error(codes.Unauthenticated, "authorization must be: Bearer <token>")
		}
		if _, err := tokens.VerifyAccessToken(token); err != nil {
			return nil, status.Error(codes.Unauthenticated, "access token is invalid or expired")
		}
		return next(ctx, req)
	}
}

// loggingInterceptor logs method, status code and duration, never the payload.
func loggingInterceptor(logger *log.Logger) grpc.UnaryServerInterceptor {
	return func(ctx context.Context, req any, info *grpc.UnaryServerInfo, next grpc.UnaryHandler) (any, error) {
		start := time.Now()
		resp, err := next(ctx, req)
		logger.Printf("grpc method=%s code=%s duration=%s", info.FullMethod, status.Code(err), time.Since(start).Round(time.Microsecond))
		return resp, err
	}
}

// recoveryInterceptor turns a panic in a handler into INTERNAL instead of killing the process.
func recoveryInterceptor(logger *log.Logger) grpc.UnaryServerInterceptor {
	return func(ctx context.Context, req any, info *grpc.UnaryServerInfo, next grpc.UnaryHandler) (resp any, err error) {
		defer func() {
			if r := recover(); r != nil {
				logger.Printf("grpc: panic in %s: %v\n%s", info.FullMethod, r, debug.Stack())
				err = status.Error(codes.Internal, "internal server error")
			}
		}()
		return next(ctx, req)
	}
}
