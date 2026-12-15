# Results

## Test environment

NGINX Plus: false

NGINX Gateway Fabric:

- Commit: c39dcdc656fb227705c0c0e884e5323627bc818b
- Date: 2026-12-15T09:25:15Z
- Dirty: false

GKE Cluster:

- Node count: 12
- k8s version: v1.36.6-gke.1146000
- vCPUs per node: 16
- RAM per node: 65848228Ki
- Max pods per node: 110
- Zone: us-west1-b
- Instance Type: n2d-standard-16

## Test 1: Resources exist before startup - NumResources 30

### Time to Ready

Time To Ready Description: From when NGF starts to when the NGINX configuration is fully configured
- TimeToReadyTotal: 19s

### Event Batch Processing

- Event Batch Total: 17
- Event Batch Processing Average Time: 1ms
- Event Batch Processing distribution:
	- 500.0ms: 17
	- 1000.0ms: 17
	- 5000.0ms: 17
	- 10000.0ms: 17
	- 30000.0ms: 17
	- +Infms: 17

### NGINX Error Logs

## Test 1: Resources exist before startup - NumResources 150

### Time to Ready

Time To Ready Description: From when NGF starts to when the NGINX configuration is fully configured
- TimeToReadyTotal: 28s

### Event Batch Processing

- Event Batch Total: 20
- Event Batch Processing Average Time: 3ms
- Event Batch Processing distribution:
	- 500.0ms: 20
	- 1000.0ms: 20
	- 5000.0ms: 20
	- 10000.0ms: 20
	- 30000.0ms: 20
	- +Infms: 20

### NGINX Error Logs

## Test 2: Start NGF, deploy Gateway, wait until NGINX agent instance connects to NGF, create many resources attached to GW - NumResources 30

### Time to Ready

Time To Ready Description: From when NGINX receives the first configuration created by NGF to when the NGINX configuration is fully configured
- TimeToReadyTotal: 24s

### Event Batch Processing

- Event Batch Total: 413
- Event Batch Processing Average Time: 14ms
- Event Batch Processing distribution:
	- 500.0ms: 411
	- 1000.0ms: 413
	- 5000.0ms: 413
	- 10000.0ms: 413
	- 30000.0ms: 413
	- +Infms: 413

### NGINX Error Logs

## Test 2: Start NGF, deploy Gateway, wait until NGINX agent instance connects to NGF, create many resources attached to GW - NumResources 150

### Time to Ready

Time To Ready Description: From when NGINX receives the first configuration created by NGF to when the NGINX configuration is fully configured
- TimeToReadyTotal: 122s

### Event Batch Processing

- Event Batch Total: 1833
- Event Batch Processing Average Time: 15ms
- Event Batch Processing distribution:
	- 500.0ms: 1832
	- 1000.0ms: 1833
	- 5000.0ms: 1833
	- 10000.0ms: 1833
	- 30000.0ms: 1833
	- +Infms: 1833

### NGINX Error Logs
