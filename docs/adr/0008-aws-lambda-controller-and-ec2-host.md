# AWS Lambda Lifecycle Controller and EC2 Orca Host

An AWS **Installation** runs the **Lifecycle Controller** on AWS Lambda with Amazon DynamoDB, and runs the **Orca Host** on an `x86_64` Amazon EC2 instance with an encrypted `gp3` EBS volume.

## Decision

- **Lifecycle Controller (`controller/cmd/lambda`)**: Runs as a Go `arm64` Lambda function (`provided.al2023`) outside any VPC. A Lambda Function URL (`AuthType: NONE`, protected by application Bearer auth) receives requests from the **Lifecycle App**. A DynamoDB table (`PAY_PER_REQUEST`, `<name>-controller-state`) stores **Controller Pairing** hashes and **Orca Host** IDs with strongly consistent reads and version checks.
- **Orca Host**: Runs the pinned `linux/amd64` container image inside Docker under `systemd` on an `x86_64` EC2 instance (default `t3.medium`, Amazon Linux 2023). A default-deny Security Group blocks all inbound network connections. **Host State** lives on a separate encrypted `gp3` EBS volume mounted at `/data` with `DeleteOnTermination` disabled so **Host State** survives **Host Replacement**.
- **Controller-to-Host control**: The **Lifecycle Controller** uses AWS Systems Manager (SSM) `SendCommand` to check **Orca Relay** status (`/host/relay`) and create **Orca Pairing** links (`/host/pair`) without public ports or private VPC networking.

## Considered Options

- **AWS Lambda MicroVMs for the Orca Host**: Rejected because AWS caps each MicroVM session at 8 hours total (including suspended time) and removes local disk and memory snapshots after 8 hours. Also, MicroVM idle auto-suspend tracks only incoming HTTP requests and would suspend an active **Orca Host** that uses outbound **Orca Relay** connections.
- **VPC-attached Lambda for the Lifecycle Controller**: Rejected because a VPC-attached Lambda cannot reach the EC2 or DynamoDB APIs without a paid NAT Gateway or VPC Endpoints. Placing Lambda outside the VPC and using SSM `SendCommand` keeps network costs at zero while keeping all EC2 inbound ports closed.

## Consequences

- When the **Orca Host** enters **Stop**, EC2 compute charges stop and only EBS volume storage charges remain.
- Because the **Orca Host** container targets `linux/amd64`, **Host CLI** rejects ARM64 EC2 instance types (such as `t4g.*`) during deploy.
- EBS snapshots use Amazon snapshot states (`completed`, `pending`, `error`); the AWS **Host Provider** maps them to `created`, `waiting`, and `failed` so **Host Replacement** works identically in the **Lifecycle App**.
