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

package main

import (
	"context"
	"os/signal"
	"syscall"

	"github.com/rkosegi/db2rest-bridge/pkg/cmd/client"
	"github.com/rkosegi/db2rest-bridge/pkg/cmd/server"
	"github.com/rkosegi/db2rest-bridge/pkg/cmd/version"
	"github.com/spf13/cobra"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	cmd := cobra.Command{}
	cmd.AddCommand(client.New())
	cmd.AddCommand(server.New())
	cmd.AddCommand(version.New())

	if err := cmd.ExecuteContext(ctx); err != nil {
		panic(err)
	}
}
