package main

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/redis/go-redis/v9"
	"github.com/rs/zerolog"
	"github.com/segmentio/kafka-go"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"

	custodyv1 "github.com/stevoly1/cryptolend/gen/custody/v1"
)

func main() {
	// Structured logger (human-friendly in dev)
	logger := zerolog.New(zerolog.ConsoleWriter{Out: os.Stderr}).With().Timestamp().Logger()

	cfg := loadConfig()

	ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer cancel()

	// ---------- Database ----------
	pool, err := pgxpool.New(ctx, cfg.DBUrl)
	if err != nil {
		logger.Fatal().Err(err).Msg("failed to create DB pool")
	}
	defer pool.Close()
	if err := pool.Ping(ctx); err != nil {
		logger.Fatal().Err(err).Msg("failed to ping DB")
	}
	logger.Info().Msg("connected to PostgreSQL")

	// ---------- Redis ----------
	redisClient := redis.NewClient(&redis.Options{Addr: cfg.RedisAddr})
	if err := redisClient.Ping(ctx).Err(); err != nil {
		logger.Warn().Err(err).Msg("redis not available (non-fatal)")
	}
	defer redisClient.Close()

	// ---------- Kafka ----------
	kafkaWriter := &kafka.Writer{
		Addr:         kafka.TCP(cfg.KafkaBrokers...),
		Topic:        "lending.events",
		Balancer:     &kafka.LeastBytes{},
		BatchTimeout: 10 * time.Millisecond,
		BatchSize:    100,
		Async:        false,
	}
	defer kafkaWriter.Close()

	// ---------- gRPC connection to Custody Service ----------
	custodyConn, err := grpc.DialContext(ctx, cfg.CustodyAddr,
		grpc.WithTransportCredentials(insecure.NewCredentials()),
		grpc.WithBlock(),
	)
	if err != nil {
		logger.Fatal().Err(err).Msg("failed to connect to custody service")
	}
	defer custodyConn.Close()
	custodyClient := custodyv1.NewCustodyServiceClient(custodyConn)
	_ = custodyClient // will be injected later

	// ---------- Database queries (generated) ----------
	// queries := generated.New(pool)  // uncomment when you have the generated package

	// ---------- HTTP Router ----------
	r := chi.NewRouter()
	r.Use(middleware.RequestID)
	r.Use(middleware.RealIP)
	r.Use(middleware.Logger)
	r.Use(middleware.Recoverer)
	r.Use(middleware.Timeout(30 * time.Second))

	r.Get("/health", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		fmt.Fprint(w, `{"status":"ok"}`)
	})

	srv := &http.Server{
		Addr:         ":" + cfg.HTTPPort,
		Handler:      r,
		ReadTimeout:  5 * time.Second,
		WriteTimeout: 10 * time.Second,
		IdleTimeout:  120 * time.Second,
	}

	go func() {
		logger.Info().Str("port", cfg.HTTPPort).Msg("starting HTTP server")
		if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			logger.Fatal().Err(err).Msg("HTTP server failed")
		}
	}()

	<-ctx.Done()
	logger.Info().Msg("shutting down...")

	shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer shutdownCancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		logger.Fatal().Err(err).Msg("HTTP server forced to shutdown")
	}
	logger.Info().Msg("server stopped")
}

// ---------- Config ----------
type config struct {
	DBUrl        string
	RedisAddr    string
	KafkaBrokers []string
	CustodyAddr  string
	HTTPPort     string
}

func loadConfig() config {
	return config{
		DBUrl:        getEnv("DATABASE_URL", "postgres://lend:lendpass@localhost:5432/lending_platform?sslmode=disable"),
		RedisAddr:    getEnv("REDIS_ADDR", "localhost:6379"),
		KafkaBrokers: []string{getEnv("KAFKA_BROKER", "localhost:9092")},
		CustodyAddr:  getEnv("CUSTODY_ADDR", "localhost:9091"),
		HTTPPort:     getEnv("HTTP_PORT", "8080"),
	}
}

func getEnv(key, fallback string) string {
	if v, ok := os.LookupEnv(key); ok {
		return v
	}
	return fallback
}
