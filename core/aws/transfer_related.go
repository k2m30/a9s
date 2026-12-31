// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

// transfer_related.go contains Transfer Family server related-resource
// checker functions. The fetcher's DescribeServer pass already carries every
// field these checkers read, so none of them describes the server again.
package aws

import (
	"context"

	transfertypes "github.com/aws/aws-sdk-go-v2/service/transfer/types"

	"github.com/k2m30/a9s/v3/core/resource"
)

// checkTransferACM reads DescribedServer.Certificate directly (Pattern F) —
// the FTPS server identity certificate; AS2 certificates are
// transfer-managed, not ACM, so this pivot is empty on any non-FTPS server.
// Degraded rows (RawStruct=ListedServer, which carries no Certificate
// field) type-assert cleanly to "not found" via assertStruct.
func checkTransferACM(ctx context.Context, clients any, res resource.Resource, cache resource.ResourceCache) resource.RelatedCheckResult {
	server, ok := assertStruct[transfertypes.DescribedServer](res.RawStruct)
	if !ok {
		return NotRead("acm")
	}
	if server.Certificate == nil || *server.Certificate == "" {
		return foundNone("acm", "server.Certificate")
	}
	return namedRelated(ctx, clients, cache, "acm", []string{*server.Certificate})
}

// checkTransferLambda reads IdentityProviderDetails.Function directly
// (Pattern F) when IdentityProviderType == AWS_LAMBDA — the custom
// authorizer.
func checkTransferLambda(ctx context.Context, clients any, res resource.Resource, cache resource.ResourceCache) resource.RelatedCheckResult {
	server, ok := assertStruct[transfertypes.DescribedServer](res.RawStruct)
	if !ok {
		return NotRead("lambda")
	}
	if server.IdentityProviderType != transfertypes.IdentityProviderTypeAwsLambda ||
		server.IdentityProviderDetails == nil || server.IdentityProviderDetails.Function == nil {
		return foundNone("lambda", "IdentityProviderDetails.Function")
	}
	return namedRelated(ctx, clients, cache, "lambda", []string{*server.IdentityProviderDetails.Function})
}

// checkTransferLogs reads StructuredLogDestinations directly (Pattern F).
func checkTransferLogs(ctx context.Context, clients any, res resource.Resource, cache resource.ResourceCache) resource.RelatedCheckResult {
	server, ok := assertStruct[transfertypes.DescribedServer](res.RawStruct)
	if !ok {
		return NotRead("logs")
	}
	return namedRelated(ctx, clients, cache, "logs", server.StructuredLogDestinations)
}

// checkTransferRole returns the role in LoggingRole (Pattern F).
func checkTransferRole(ctx context.Context, clients any, res resource.Resource, cache resource.ResourceCache) resource.RelatedCheckResult {
	server, ok := assertStruct[transfertypes.DescribedServer](res.RawStruct)
	if !ok {
		return NotRead("role")
	}
	if server.LoggingRole == nil || *server.LoggingRole == "" {
		return foundNone("role", "server.LoggingRole")
	}
	return namedRelated(ctx, clients, cache, "role", []string{*server.LoggingRole})
}

// checkTransferSubnet reads EndpointDetails.SubnetIds directly (Pattern F);
// present only when EndpointType == VPC.
func checkTransferSubnet(ctx context.Context, clients any, res resource.Resource, cache resource.ResourceCache) resource.RelatedCheckResult {
	server, ok := assertStruct[transfertypes.DescribedServer](res.RawStruct)
	if !ok {
		return NotRead("subnet")
	}
	if server.EndpointDetails == nil || len(server.EndpointDetails.SubnetIds) == 0 {
		return foundNone("subnet", "server.EndpointDetails.SubnetIds")
	}
	return namedRelated(ctx, clients, cache, "subnet", server.EndpointDetails.SubnetIds)
}

// checkTransferEIP reads EndpointDetails.AddressAllocationIds directly
// (Pattern F); present only when EndpointType == VPC on an internet-facing
// server. AllocationIds already match the eip type's canonical Resource.ID
// (eip.go's FetchElasticIPs sets Resource.ID = AllocationId directly).
func checkTransferEIP(ctx context.Context, clients any, res resource.Resource, cache resource.ResourceCache) resource.RelatedCheckResult {
	server, ok := assertStruct[transfertypes.DescribedServer](res.RawStruct)
	if !ok {
		return NotRead("eip")
	}
	if server.EndpointDetails == nil || len(server.EndpointDetails.AddressAllocationIds) == 0 {
		return foundNone("eip", "server.EndpointDetails.AddressAllocationIds")
	}
	return namedRelated(ctx, clients, cache, "eip", server.EndpointDetails.AddressAllocationIds)
}

// checkTransferVPC reads EndpointDetails.VpcId directly (Pattern F);
// present only when EndpointType == VPC.
func checkTransferVPC(ctx context.Context, clients any, res resource.Resource, cache resource.ResourceCache) resource.RelatedCheckResult {
	server, ok := assertStruct[transfertypes.DescribedServer](res.RawStruct)
	if !ok {
		return NotRead("vpc")
	}
	if server.EndpointDetails == nil || server.EndpointDetails.VpcId == nil || *server.EndpointDetails.VpcId == "" {
		return foundNone("vpc", "server.EndpointDetails.VpcId")
	}
	return namedRelated(ctx, clients, cache, "vpc", []string{*server.EndpointDetails.VpcId})
}

// checkTransferVPCE reads EndpointDetails.VpcEndpointId directly (Pattern
// F); present only when EndpointType == VPC — the hop that carries the
// security groups.
func checkTransferVPCE(ctx context.Context, clients any, res resource.Resource, cache resource.ResourceCache) resource.RelatedCheckResult {
	server, ok := assertStruct[transfertypes.DescribedServer](res.RawStruct)
	if !ok {
		return NotRead("vpce")
	}
	if server.EndpointDetails == nil || server.EndpointDetails.VpcEndpointId == nil || *server.EndpointDetails.VpcEndpointId == "" {
		return foundNone("vpce", "server.EndpointDetails.VpcEndpointId")
	}
	return namedRelated(ctx, clients, cache, "vpce", []string{*server.EndpointDetails.VpcEndpointId})
}
