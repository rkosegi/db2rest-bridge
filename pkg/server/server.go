/*
Copyright 2024 Richard Kosegi

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package server

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/go-sql-driver/mysql"
	"github.com/gorilla/handlers"
	"github.com/gorilla/mux"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
	"github.com/prometheus/client_golang/prometheus/promhttp"
	"github.com/rkosegi/db2rest-bridge/pkg/api"
	"github.com/rkosegi/db2rest-bridge/pkg/crud"
	"github.com/rkosegi/db2rest-bridge/pkg/types"
	"github.com/rkosegi/go-http-commons/middlewares"
	"github.com/rkosegi/go-http-commons/openapi"
	"github.com/rkosegi/go-http-commons/output"
	"modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"
)

var (
	mysqlError2status = map[uint16]int{
		// attempt to create record with a key that is already taken
		1062: http.StatusConflict,
		// Field doesn't have a default value
		1364: http.StatusBadRequest,
		// foreign key constraints
		1451: http.StatusConflict,
		1452: http.StatusConflict,
	}
	sqliteError2status = map[int]int{
		// attempt to create record with a key that is already taken
		sqlite3.SQLITE_CONSTRAINT_UNIQUE:     http.StatusConflict,
		sqlite3.SQLITE_CONSTRAINT_PRIMARYKEY: http.StatusConflict,
		// column is NOT NULL and no value was provided
		sqlite3.SQLITE_CONSTRAINT_NOTNULL: http.StatusBadRequest,
		// CHECK constraint violated
		sqlite3.SQLITE_CONSTRAINT_CHECK: http.StatusBadRequest,
		// foreign key constraints
		sqlite3.SQLITE_CONSTRAINT_FOREIGNKEY: http.StatusConflict,
	}
	httpDuration = promauto.NewSummaryVec(prometheus.SummaryOpts{
		Namespace: "db2rest",
		Name:      "http_duration_seconds",
		Help:      "Duration of HTTP requests.",
	}, []string{"backend", "entity", "method", "status"})
	httpRequestBytes = promauto.NewCounterVec(prometheus.CounterOpts{
		Namespace: "db2rest",
		Name:      "http_request_bytes",
		Help:      "Total bytes of HTTP requests.",
	}, []string{"backend", "entity", "method", "status"})
	httpResponseBytes = promauto.NewCounterVec(prometheus.CounterOpts{
		Namespace: "db2rest",
		Name:      "http_response_bytes",
		Help:      "Total bytes of HTTP responses.",
	}, []string{"backend", "entity", "method", "status"})

	out = output.NewBuilder().
		WithErrorMapper(func(w http.ResponseWriter, err error) bool {
			if me, ok := errors.AsType[*mysql.MySQLError](err); ok {
				status := http.StatusInternalServerError
				// map mysql error code to http status code
				if x, ok := mysqlError2status[me.Number]; ok {
					status = x
				}
				w.WriteHeader(status)
				_, _ = w.Write([]byte(me.Message))
				return true
			}
			if se, ok := errors.AsType[*sqlite.Error](err); ok {
				status := http.StatusInternalServerError
				// map (extended) sqlite error code to http status code
				if x, ok := sqliteError2status[se.Code()]; ok {
					status = x
				}
				w.WriteHeader(status)
				_, _ = w.Write([]byte(se.Error()))
				return true
			}
			if be, ok := errors.AsType[*types.ErrorWithStatus](err); ok {
				w.Header().Set("Content-Type", "text/plain; charset=utf-8")
				if be.Status != 0 {
					w.WriteHeader(be.Status)
				}
				_, _ = fmt.Fprintf(w, "%v", err)
				return true
			}
			return false
		}).
		Build()
)

type restServer struct {
	cfg     *api.Config
	server  *http.Server
	crudMap crud.NameToCrudMap
	l       *slog.Logger
}

func (rs *restServer) Close() error {
	return rs.crudMap.Close()
}

func (rs *restServer) Run(ctx context.Context) (err error) {
	rs.crudMap = make(crud.NameToCrudMap)
	for n, be := range rs.cfg.Backends {
		rs.l.Debug("Opening backend", "name", n)
		if err = be.Open(ctx); err != nil {
			rs.l.Error("Unable to open backend", "backend", n)
			return err
		}
		rs.crudMap[n] = crud.New(be, rs.l.With("name", n))
	}
	mws := []api.MiddlewareFunc{middlewares.NewLoggingBuilder().WithLogger(rs.l).Build()}

	cors := handlers.CORS(
		handlers.AllowedMethods([]string{
			http.MethodHead,
			http.MethodGet,
			http.MethodPost,
			http.MethodPut,
			http.MethodDelete,
		}),
		handlers.AllowedOrigins(rs.cfg.Server.Cors.AllowedOrigins),
		handlers.MaxAge(rs.cfg.Server.Cors.MaxAge),
		handlers.AllowedHeaders([]string{"Content-Type"}),
	)

	r := mux.NewRouter()
	r.HandleFunc("/spec/openapi.v1.json", openapi.SpecHandler(api.PathToRawSpec))
	r.HandleFunc("/health", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("OK\n"))
	})

	if rs.cfg.Server.Telemetry.Enabled {
		mws = append(mws, middlewares.NewInterceptorBuilder().
			WithRequestFilter(func(r *http.Request) bool {
				return strings.HasPrefix(r.URL.Path, rs.cfg.Server.APIPrefix)
			}).
			WithCallback(func(resp middlewares.InterceptedResponse) {
				req := resp.Request()
				p := req.URL.Path
				p = strings.TrimPrefix(p, rs.cfg.Server.APIPrefix)
				p = strings.TrimPrefix(p, "/")
				start := time.Now()
				if parts := strings.SplitN(p, "/", 3); len(parts) > 1 {
					httpDuration.WithLabelValues(parts[0], parts[1], req.Method,
						strconv.Itoa(resp.Status())).Observe(time.Until(start).Seconds())
					if req.ContentLength > 0 {
						httpRequestBytes.WithLabelValues(parts[0], parts[1], req.Method,
							strconv.Itoa(resp.Status())).Add(float64(req.ContentLength))
					}
					httpResponseBytes.WithLabelValues(parts[0], parts[1], req.Method,
						strconv.Itoa(resp.Status())).Add(float64(resp.Written()))
				}
			}).
			Build())
		r.Handle(rs.cfg.Server.Telemetry.Path, promhttp.Handler())
	}

	rs.l.InfoContext(ctx, "starting server", "listen-address", rs.cfg.Server.ListenAddress,
		"api-prefix", rs.cfg.Server.APIPrefix)

	return rs.cfg.Server.RunUntil(&http.Server{
		Handler: cors(api.HandlerWithOptions(rs, api.GorillaServerOptions{
			BaseURL:     rs.cfg.Server.APIPrefix,
			BaseRouter:  r,
			Middlewares: mws,
		})),
	}, ctx.Done())
}
