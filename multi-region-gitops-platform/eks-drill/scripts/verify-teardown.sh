#!/usr/bin/env bash
# Post-teardown verification: asserts that NOTHING billable is left.
# Read-only. Exit 1 if any residual resource is found.
set -euo pipefail
# shellcheck source=lib.sh
. "$(dirname "$0")/lib.sh"
need aws jq
ev "== residual-resource checklist =="
RES=0
resid() { # resid <label> <list-of-ids>
  if [ -z "$2" ] || [ "$2" = "None" ]; then ev "CLEAN  $1"; else ev "RESIDUAL $1: $(echo "$2" | tr '\n\t' '  ')"; RES=$((RES + 1)); fi
}

resid "EKS cluster"            "$(aws eks list-clusters --query "clusters[?starts_with(@, 'eks-drill')]" --output text)"
resid "managed node groups"    "$(aws eks describe-nodegroup --cluster-name "$CLUSTER" --nodegroup-name drill-a --query nodegroup.nodegroupName --output text 2>/dev/null || true)"
resid "EC2 instances (not terminated)" "$(aws ec2 describe-instances --filters "Name=tag:$DRILL_TAG_KEY,Values=$DRILL_TAG_VALUE" "Name=instance-state-name,Values=pending,running,stopping,stopped,shutting-down" --query 'Reservations[].Instances[].InstanceId' --output text)"
resid "EC2 instances by cluster tag" "$(aws ec2 describe-instances --filters "Name=tag:eks:cluster-name,Values=$CLUSTER" "Name=instance-state-name,Values=pending,running,stopping,stopped,shutting-down" --query 'Reservations[].Instances[].InstanceId' --output text)"
resid "load balancers (ALB/NLB)" "$(aws elbv2 describe-load-balancers --query "LoadBalancers[?contains(LoadBalancerName,'k8s-') || contains(LoadBalancerName,'eks-drill')].LoadBalancerArn" --output text)"
resid "target groups"          "$(aws elbv2 describe-target-groups --query "TargetGroups[?starts_with(TargetGroupName,'k8s-')].TargetGroupArn" --output text)"
resid "EBS volumes (any state)" "$( { aws ec2 describe-volumes --filters "Name=tag:$DRILL_TAG_KEY,Values=$DRILL_TAG_VALUE" --query 'Volumes[].VolumeId' --output text; aws ec2 describe-volumes --filters "Name=tag:kubernetes.io/cluster/$CLUSTER,Values=owned" --query 'Volumes[].VolumeId' --output text; aws ec2 describe-volumes --filters "Name=tag:ebs.csi.aws.com/cluster,Values=true" --query 'Volumes[].VolumeId' --output text; } | tr '\t' '\n' | sort -u)"
resid "EBS snapshots"          "$(aws ec2 describe-snapshots --owner-ids self --filters "Name=tag:$DRILL_TAG_KEY,Values=$DRILL_TAG_VALUE" --query 'Snapshots[].SnapshotId' --output text)"
resid "NAT gateways (not deleted)" "$(aws ec2 describe-nat-gateways --filter "Name=tag:$DRILL_TAG_KEY,Values=$DRILL_TAG_VALUE" "Name=state,Values=pending,available,deleting" --query 'NatGateways[].NatGatewayId' --output text)"
resid "Elastic IPs"            "$(aws ec2 describe-addresses --filters "Name=tag:$DRILL_TAG_KEY,Values=$DRILL_TAG_VALUE" --query 'Addresses[].AllocationId' --output text)"
resid "VPCs"                   "$(aws ec2 describe-vpcs --filters "Name=tag:$DRILL_TAG_KEY,Values=$DRILL_TAG_VALUE" --query 'Vpcs[].VpcId' --output text)"
resid "network interfaces"     "$(aws ec2 describe-network-interfaces --filters "Name=tag:cluster.k8s.amazonaws.com/name,Values=$CLUSTER" --query 'NetworkInterfaces[].NetworkInterfaceId' --output text)"
resid "security groups (k8s-*, eks-drill*)" "$(aws ec2 describe-security-groups --filters "Name=tag:$DRILL_TAG_KEY,Values=$DRILL_TAG_VALUE" --query 'SecurityGroups[].GroupId' --output text)"
resid "CloudWatch log groups"  "$(aws logs describe-log-groups --log-group-name-prefix "/aws/eks/$CLUSTER" --query 'logGroups[].logGroupName' --output text)"
resid "IAM roles eks-drill*"   "$(aws iam list-roles --query "Roles[?starts_with(RoleName,'eks-drill')].RoleName" --output text)"
resid "IAM OIDC providers"     "$(aws iam list-open-id-connect-providers --query "OpenIDConnectProviderList[?contains(Arn,'oidc.eks.$DRILL_REGION')].Arn" --output text | while read -r a; do [ -n "$a" ] && aws iam get-open-id-connect-provider --open-id-connect-provider-arn "$a" --query "Tags[?Key=='$DRILL_TAG_KEY'].Value" --output text | grep -q "$DRILL_TAG_VALUE" && echo "$a"; done || true)"
resid "S3 drill bucket"        "$(aws s3api list-buckets --query "Buckets[?starts_with(Name,'eks-drill-irsa-')].Name" --output text)"
# Catch-all: anything still carrying the drill tag, whatever its type.
resid "tagged resources (resourcegroupstaggingapi)" "$(aws resourcegroupstaggingapi get-resources --tag-filters "Key=$DRILL_TAG_KEY,Values=$DRILL_TAG_VALUE" --query 'ResourceTagMappingList[].ResourceARN' --output text)"
if [ -d "$DRILL_ROOT/tofu/.terraform" ]; then
  resid "tofu state entries" "$(tofu -chdir="$DRILL_ROOT/tofu" state list 2>/dev/null || true)"
fi

if [ "$RES" -eq 0 ]; then ev "RESULT teardown-verification: CLEAN (0 residual resource classes)"; else ev "RESULT teardown-verification: $RES residual class(es). Delete by hand, then re-run. Billing continues until they are gone."; exit 1; fi
