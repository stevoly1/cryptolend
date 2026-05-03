package main

import (
	"net"
	"os"
	"os/signal"
	"syscall"

	"github.com/rs/zerolog"
	"google.golang.org/grpc"
	"google.golang.org/grpc/reflection"

	custodyv1 "github.com/stevoly1/cryptolend/gen/custody/v1"
)

type custodyServer struct {
	custodyv1.UnimplementedCustodyServiceServer
}

func main() {
	logger := zerolog.New(zerolog.ConsoleWriter{Out: os.Stderr}).With().Timestamp().Logger()

	lis, err := net.Listen("tcp", ":9091")
	if err != nil {
		logger.Fatal().Err(err).Msg("failed to listen on :9091")
	}

	srv := grpc.NewServer()
	custodyv1.RegisterCustodyServiceServer(srv, &custodyServer{})
	reflection.Register(srv) // for grpcurl debugging

	go func() {
		logger.Info().Msg("Custody gRPC server starting on :9091")
		if err := srv.Serve(lis); err != nil {
			logger.Fatal().Err(err).Msg("gRPC server failed")
		}
	}()

	quit := make(chan os.Signal, 1)
	signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)
	<-quit
	logger.Info().Msg("shutting down gRPC server...")
	srv.GracefulStop()
}
