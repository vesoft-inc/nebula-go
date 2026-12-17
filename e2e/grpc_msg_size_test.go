// Copyright 2026 vesoft inc. All Rights Reserved.
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//	http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.
package e2e

import (
	"context"
	"fmt"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	nebula_ng "github.com/vesoft-inc/nebula-go/v5"
	"github.com/vesoft-inc/nebula-go/v5/pkg/types"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

const (
	grpcMsgSizeLimit = 16 << 10
	grpcMsgSizeRows  = 500
	grpcMsgSizeWidth = 128
)

// The 500 distinct strings alone exceed the receive limit. Each 16-row
// batch has at most 6 KiB of string data, leaving room for encoding overhead.
var grpcMsgSizeQuery = fmt.Sprintf(`/*+ SET_VAR(exec_batch_size=16) */
FOR i IN range(1,%d) RETURN i AS i ORDER BY i
NEXT RETURN repeat(CAST(i AS STRING),%d) AS payload`, grpcMsgSizeRows, grpcMsgSizeWidth)

func newLimitedGRPCClient(t *testing.T) types.Client {
	t.Helper()
	address := os.Getenv("NEBULA_STREAM_TEST_ADDRESS")
	if address == "" {
		address = nebulaAddress
	}
	client, err := nebula_ng.NewNebulaClient(address, nebulaUser, nebulaPassword,
		nebula_ng.WithClientGRPCMsgSize(0, grpcMsgSizeLimit),
		nebula_ng.WithClientRequestTimeout(15*time.Second))
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, client.Close()) })
	return client
}

func TestGRPCReceiveLimitUnary(t *testing.T) {
	client := newLimitedGRPCClient(t)

	_, err := client.Execute(grpcMsgSizeQuery)
	require.ErrorContains(t, err, "grpc: received message larger than max")
	require.Equal(t, codes.ResourceExhausted, status.Code(err))
}

func TestGRPCReceiveLimitStreaming(t *testing.T) {
	client := newLimitedGRPCClient(t)
	streamClient, ok := client.(types.StreamingClient)
	require.True(t, ok, "client must support StreamingExecute")
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	result, err := streamClient.StreamingExecute(ctx, grpcMsgSizeQuery)
	require.NoError(t, err)
	defer func() { require.NoError(t, result.Close()) }()

	rows := 0
	for result.HasNext() {
		row, err := result.Next()
		require.NoError(t, err)
		value, err := row.GetValueByIndex(0)
		require.NoError(t, err)
		payload, err := value.AsString()
		require.NoError(t, err)
		rows++
		require.Equal(t, strings.Repeat(strconv.Itoa(rows), grpcMsgSizeWidth), string(payload), "row %d", rows)
	}
	require.NoError(t, result.Err())
	require.Equal(t, grpcMsgSizeRows, rows)
}
