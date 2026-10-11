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
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"text/template"

	"github.com/prometheus/common/version"
	"github.com/rkosegi/db2rest-bridge/pkg/api"
	"github.com/rkosegi/db2rest-bridge/pkg/crud"
	"github.com/rkosegi/db2rest-bridge/pkg/query"
	"github.com/rkosegi/db2rest-bridge/pkg/types"
	capi "github.com/rkosegi/go-http-commons/api"
)

func (rs *restServer) handleBackend(writer http.ResponseWriter, request *http.Request, backend string, handler BackendHandler) {
	var (
		c  crud.Interface
		ok bool
	)
	if c, ok = rs.crudMap[backend]; !ok {
		out.SendWithStatus(writer, fmt.Sprintf("no such backend: %s", backend), http.StatusBadRequest)
		return
	}

	handler(c, writer, request)
}

func (rs *restServer) handleEntity(writer http.ResponseWriter, request *http.Request, backend, entity string, handler EntityHandler) {
	if !query.ValidEntityName(entity) {
		out.SendWithStatus(writer, types.NewErrorWithStatus("invalid entity name", http.StatusBadRequest),
			http.StatusBadRequest)
		return
	}
	rs.handleBackend(writer, request, backend, func(c crud.Interface, writer http.ResponseWriter, request *http.Request) {
		handler(c, entity, writer, request)
	})
}

func (rs *restServer) handleItem(writer http.ResponseWriter, request *http.Request, backend, entity, item string, handler ItemHandler) {
	rs.handleEntity(writer, request, backend, entity, func(c crud.Interface, entity string, writer http.ResponseWriter, request *http.Request) {
		handler(c, entity, item, writer, request)
	})
}

func (rs *restServer) GetVersionInfo(w http.ResponseWriter, _ *http.Request) {
	out.SendWithStatus(w, &capi.SystemVersionInfo{
		BuildTime: &version.BuildDate,
		BuildUser: &version.BuildUser,
		Revision:  &version.Revision,
		Version:   &version.Version,
	}, http.StatusOK)
}

func extractIds(objs []api.UntypedDto, idCol string) ([]any, error) {
	var ids []any
	for _, obj := range objs {
		if id, ok := obj[idCol]; ok {
			ids = append(ids, id)
		} else {
			return nil, fmt.Errorf("can't extract ID column (%s) value from object %v", idCol, obj)
		}
	}
	return ids, nil
}

func textCap(inText string, cap int) string {
	if len(inText) <= cap {
		return inText
	}
	if cap < 4 {
		return inText[0:cap]
	}
	return inText[0:cap-4] + " ..."
}

// singleVarRE matches template that consists of single variable reference only, e.g. "{{ .id }}"
var singleVarRE = regexp.MustCompile(`^\{\{\s*\.([A-Za-z_][A-Za-z0-9_]*)\s*}}$`)

// renderString renders text as go template using vars as data.
// Template that is just a reference to single variable ("{{ .id }}") evaluates to variable value itself,
// so its type (number, bool, null) is preserved. Any other template evaluates to string.
// Text without "{{" is returned as-is. Reference to undefined variable is an error.
func renderString(in string, vars map[string]any) (any, error) {
	if !strings.Contains(in, "{{") {
		return in, nil
	}
	if m := singleVarRE.FindStringSubmatch(in); m != nil {
		if v, ok := vars[m[1]]; ok {
			return v, nil
		}
		return nil, fmt.Errorf("undefined variable '%s' in template '%s'", m[1], textCap(in, 40))
	}
	tp, err := template.New("tmpl").Option("missingkey=error").Parse(in)
	if err != nil {
		return nil, fmt.Errorf("invalid template '%s': %w", textCap(in, 40), err)
	}
	var sb strings.Builder
	if err = tp.Execute(&sb, vars); err != nil {
		return nil, fmt.Errorf("failed to render template '%s': %w", textCap(in, 40), err)
	}
	return sb.String(), nil
}

// renderKey renders map key, which must always be a string.
func renderKey(in string, vars map[string]any) (string, error) {
	v, err := renderString(in, vars)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%v", v), nil
}

// renderValue recursively renders all strings (including map keys) within value.
// Input is never modified.
func renderValue(in any, vars map[string]any) (any, error) {
	switch x := in.(type) {
	case string:
		return renderString(x, vars)
	case map[string]any:
		return renderMap(x, vars)
	case api.UntypedDto:
		return renderMap(x, vars)
	case []any:
		o := make([]any, len(x))
		for i, item := range x {
			var err error
			if o[i], err = renderValue(item, vars); err != nil {
				return nil, err
			}
		}
		return o, nil
	default:
		return in, nil
	}
}

func renderMap(in map[string]any, vars map[string]any) (api.UntypedDto, error) {
	o := make(api.UntypedDto, len(in))
	for k, v := range in {
		rk, err := renderKey(k, vars)
		if err != nil {
			return nil, err
		}
		if o[rk], err = renderValue(v, vars); err != nil {
			return nil, err
		}
	}
	return o, nil
}
