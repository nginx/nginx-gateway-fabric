# Results

## Test environment

NGINX Plus: false

NGINX Gateway Fabric:

- Commit: f1e2ae8d8e3260d9dccb1489d9de1140f2a0e607
- Date: 2026-12-30T11:31:06Z
- Dirty: false

GKE Cluster:

- Node count: 12
- k8s version: v1.36.6-gke.1146000
- vCPUs per node: 16
- RAM per node: 65848224Ki
- Max pods per node: 110
- Zone: us-west1-b
- Instance Type: n2d-standard-16

## Test1: Running latte path based routing

```text
Requests      [total, rate, throughput]         30000, 1000.01, 999.99
Duration      [total, attack, wait]             30s, 30s, 726.81µs
Latencies     [min, mean, 50, 90, 95, 99, max]  568.081µs, 710.92µs, 688.481µs, 767.54µs, 807.109µs, 936.12µs, 17.529ms
Bytes In      [total, mean]                     4800000, 160.00
Bytes Out     [total, mean]                     0, 0.00
Success       [ratio]                           100.00%
Status Codes  [code:count]                      200:30000  
Error Set:
```

## Test2: Running coffee header based routing

```text
Requests      [total, rate, throughput]         30000, 1000.04, 1000.01
Duration      [total, attack, wait]             30s, 29.999s, 769.485µs
Latencies     [min, mean, 50, 90, 95, 99, max]  582.86µs, 746.608µs, 724.994µs, 804.096µs, 840.635µs, 998.083µs, 19.76ms
Bytes In      [total, mean]                     4830000, 161.00
Bytes Out     [total, mean]                     0, 0.00
Success       [ratio]                           100.00%
Status Codes  [code:count]                      200:30000  
Error Set:
```

## Test3: Running coffee query based routing

```text
Requests      [total, rate, throughput]         30000, 1000.03, 1000.00
Duration      [total, attack, wait]             30s, 29.999s, 702.702µs
Latencies     [min, mean, 50, 90, 95, 99, max]  597.669µs, 734.57µs, 714.825µs, 795.042µs, 831.523µs, 984.076µs, 19.191ms
Bytes In      [total, mean]                     5070000, 169.00
Bytes Out     [total, mean]                     0, 0.00
Success       [ratio]                           100.00%
Status Codes  [code:count]                      200:30000  
Error Set:
```

## Test4: Running tea GET method based routing

```text
Requests      [total, rate, throughput]         30000, 1000.03, 1000.01
Duration      [total, attack, wait]             30s, 29.999s, 642.165µs
Latencies     [min, mean, 50, 90, 95, 99, max]  585.429µs, 725.625µs, 706.157µs, 781.928µs, 816.498µs, 961.727µs, 15.159ms
Bytes In      [total, mean]                     4740000, 158.00
Bytes Out     [total, mean]                     0, 0.00
Success       [ratio]                           100.00%
Status Codes  [code:count]                      200:30000  
Error Set:
```

## Test5: Running tea POST method based routing

```text
Requests      [total, rate, throughput]         30000, 1000.04, 1000.02
Duration      [total, attack, wait]             30s, 29.999s, 637.647µs
Latencies     [min, mean, 50, 90, 95, 99, max]  580.919µs, 727.772µs, 708.137µs, 789.425µs, 829.372µs, 968.516µs, 24.136ms
Bytes In      [total, mean]                     4740000, 158.00
Bytes Out     [total, mean]                     0, 0.00
Success       [ratio]                           100.00%
Status Codes  [code:count]                      200:30000  
Error Set:
```
