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
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"

	"github.com/rkosegi/db2rest-bridge/pkg/api"
	"github.com/rkosegi/db2rest-bridge/pkg/client"
	"github.com/rkosegi/db2rest-bridge/pkg/query"
	"github.com/rkosegi/yaml-toolkit/fluent"
	"github.com/spf13/cobra"
)

type cmdData struct {
	profile    string
	configFile string
	lc         *api.Config
	endpoint   string
	entityName string
	backend    string

	// get, update, delete
	id string

	// list
	offset uint64
	size   int
	filter string
}

// resolveEndpoint picks client profile to use, in order of precedence:
// explicit --profile flag, active_client_profile from config file, "default".
func (cd *cmdData) resolveEndpoint(explicitProfile bool) error {
	if cd.lc.ClientProfiles == nil {
		return errors.New("no client profiles found in the config file")
	}
	name := "default"
	if explicitProfile {
		name = cd.profile
	} else if cd.lc.ActiveClientProfile != nil && len(*cd.lc.ActiveClientProfile) > 0 {
		name = *cd.lc.ActiveClientProfile
	}
	p, ok := (*cd.lc.ClientProfiles)[name]
	if !ok {
		return fmt.Errorf("no such client profile: %s", name)
	}
	cd.endpoint = p.Url
	return nil
}

func (cd *cmdData) rawClient() (client.RawInterface, error) {
	if len(cd.backend) == 0 {
		return nil, errors.New("backend name is required (--backend <name>)")
	}
	if len(cd.entityName) == 0 {
		return nil, errors.New("entity name is required (--entity <name>)")
	}
	c, err := client.New[api.UntypedDto](cd.endpoint, cd.backend, cd.entityName)
	if err != nil {
		return nil, err
	}
	return c.Raw(), nil
}

func printJSON(w io.Writer, v any) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	// keep characters such as '&', '<' and '>' as they are
	enc.SetEscapeHTML(false)
	return enc.Encode(v)
}

func addEntityFlags(cmd *cobra.Command, cd *cmdData) {
	cmd.Flags().StringVar(&cd.backend, "backend", "", "Name of backend to interact with")
	cmd.Flags().StringVar(&cd.entityName, "entity", "", "Name of entity to act on")
}

func getCmd(cd *cmdData) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "get [id]",
		Short: "Get single entity instance",
		Long: "Get single entity instance by its ID and print it as JSON. " +
			"ID is passed verbatim, it may contain any characters, including '/'.",
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) == 1 {
				cd.id = args[0]
			}
			if len(cd.id) == 0 {
				return errors.New("ID is required (--id <id>)")
			}
			c, err := cd.rawClient()
			if err != nil {
				return err
			}
			item, err := c.Get(cmd.Context(), cd.id)
			if err != nil {
				return err
			}
			return printJSON(cmd.OutOrStdout(), item)
		},
	}
	addEntityFlags(cmd, cd)
	cmd.Flags().StringVar(&cd.id, "id", "", "ID of entity instance")
	return cmd
}

func backendsCmd(cd *cmdData) *cobra.Command {
	return &cobra.Command{
		Use:   "backends",
		Short: "List backends",
		RunE: func(cmd *cobra.Command, args []string) (err error) {
			cl, err := client.NewApi(cd.endpoint)
			if err != nil {
				return err
			}

			lbr, err := cl.ListBackendsWithResponse(cmd.Context())
			if err != nil {
				return err
			}

			if lbr.StatusCode() != http.StatusOK {
				return errors.New(lbr.Status())
			}

			for _, name := range *lbr.JSON200 {
				_, _ = fmt.Fprintln(cmd.OutOrStdout(), name)
			}

			return nil
		},
	}
}

func listCmd(cd *cmdData) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List entity instances",
		Long: "List entity instances and print result as JSON. " +
			`Optional filter uses same JSON format as REST API, e.g. '{"simple":{"name":"id","op":"=","val":"/tmp/x"}}'.`,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cd.rawClient()
			if err != nil {
				return err
			}
			b := query.NewBuilder().Paging(cd.offset, cd.size)
			if len(cd.filter) > 0 {
				fe, err := query.DecodeFilter(cd.filter)
				if err != nil {
					return fmt.Errorf("invalid filter: %w", err)
				}
				b = b.Filter(fe)
			}
			res, err := c.List(cmd.Context(), b.Build())
			if err != nil {
				return err
			}
			return printJSON(cmd.OutOrStdout(), res)
		},
	}
	addEntityFlags(cmd, cd)
	cmd.Flags().Uint64Var(&cd.offset, "offset", 0, "Offset from beginning of the view")
	cmd.Flags().IntVar(&cd.size, "size", 20, "How many instances to list. Actual value is also limited on server side")
	cmd.Flags().StringVar(&cd.filter, "filter", "", "Filter expression in JSON format")
	return cmd
}

func New() *cobra.Command {
	cd := &cmdData{
		profile:    "default",
		configFile: "config.yaml",
	}

	cmd := &cobra.Command{
		Use:   "client",
		Short: "Runs a client",
		PersistentPreRunE: func(cmd *cobra.Command, args []string) error {
			if len(cd.profile) == 0 {
				return errors.New("profile name is required (--profile <name>)")
			}
			if len(cd.configFile) == 0 {
				return errors.New("config file name is required (--config <config file>)")
			}
			cd.lc = fluent.NewConfigHelper[api.Config]().Load(cd.configFile).Result()
			if err := cd.resolveEndpoint(cmd.Flags().Changed("profile")); err != nil {
				return err
			}
			// arguments are valid at this point, don't print usage for errors returned by server
			cmd.SilenceUsage = true
			return nil
		},
	}

	cmd.PersistentFlags().StringVarP(&cd.profile, "profile", "p", cd.profile, "name of client profile within the configuration")
	cmd.PersistentFlags().StringVarP(&cd.configFile, "config", "c", cd.configFile, "Path to the config file")
	cmd.AddCommand(listCmd(cd))
	cmd.AddCommand(getCmd(cd))
	cmd.AddCommand(backendsCmd(cd))
	return cmd
}
