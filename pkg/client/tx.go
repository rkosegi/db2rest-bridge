/*
Copyright 2026 Richard Kosegi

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

package client

import (
	"context"
	"log/slog"
	"net/http"

	"github.com/rkosegi/db2rest-bridge/pkg/api"
	"github.com/rkosegi/db2rest-bridge/pkg/query"
	"github.com/rkosegi/yaml-toolkit/dom"
	"github.com/rkosegi/yaml-toolkit/fluent"
)

// TxInterface executes transactions against single backend.
// All operations of a transaction are applied atomically: either all of them succeed, or none has any effect.
type TxInterface interface {
	// Execute executes ad-hoc transaction defined by caller.
	// Backend must have both "tx" and "tx_arbitrary" enabled in server configuration.
	Execute(ctx context.Context, tt api.TransactionTemplate) error
	// ExecuteTemplate executes transaction template defined in server configuration, using provided variables.
	// Backend must have "tx" enabled in server configuration.
	ExecuteTemplate(ctx context.Context, name string, vars api.UntypedDto) error
}

type txImpl struct {
	l  *slog.Logger
	be string
	c  api.ClientWithResponsesInterface
}

// NewTx creates client to execute transactions against given backend.
func NewTx(endpoint, backend string, copts ...api.ClientOption) (TxInterface, error) {
	c, err := api.NewClientWithResponses(endpoint, copts...)
	if err != nil {
		return nil, err
	}
	return &txImpl{l: slog.Default().With("backend", backend), be: backend, c: c}, nil
}

func (t *txImpl) Execute(ctx context.Context, tt api.TransactionTemplate) error {
	t.l.DebugContext(ctx, "Executing transaction", "operations", len(tt.Operations))
	resp, err := t.c.DoTransactionWithResponse(ctx, t.be, tt)
	if err != nil {
		return err
	}
	return ensureResponseCode(resp.HTTPResponse, http.StatusOK, resp.Body)
}

func (t *txImpl) ExecuteTemplate(ctx context.Context, name string, vars api.UntypedDto) error {
	t.l.DebugContext(ctx, "Executing transaction template", "template", name)
	if vars == nil {
		vars = api.UntypedDto{}
	}
	resp, err := t.c.DoTransactionFromTemplateWithResponse(ctx, t.be, name, vars)
	if err != nil {
		return err
	}
	return ensureResponseCode(resp.HTTPResponse, http.StatusOK, resp.Body)
}

func filterToDto(flt query.FilterExpression) (*api.UntypedDto, error) {
	m, err := fluent.Transform[api.UntypedDto](flt, dom.DefaultJsonCodec())
	if err != nil {
		return nil, err
	}
	return m, nil
}

// TxCreate makes transaction operation that creates new entity instance.
func TxCreate(entity string, obj api.UntypedDto) api.TransactionOperation {
	return api.TransactionOperation{Type: api.TransactionOperationTypeCREATE, Entity: entity, Object: &obj}
}

// TxUpdate makes transaction operation that updates all entity instances matching filter.
func TxUpdate(entity string, obj api.UntypedDto, flt query.FilterExpression) (api.TransactionOperation, error) {
	f, err := filterToDto(flt)
	if err != nil {
		return api.TransactionOperation{}, err
	}
	return api.TransactionOperation{Type: api.TransactionOperationTypeUPDATE, Entity: entity, Object: &obj, Filter: f}, nil
}

// TxDelete makes transaction operation that deletes all entity instances matching filter.
func TxDelete(entity string, flt query.FilterExpression) (api.TransactionOperation, error) {
	f, err := filterToDto(flt)
	if err != nil {
		return api.TransactionOperation{}, err
	}
	return api.TransactionOperation{Type: api.TransactionOperationTypeDELETE, Entity: entity, Filter: f}, nil
}
