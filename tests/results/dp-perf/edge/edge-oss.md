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

## Test1: Running latte path based routing

```text
Requests      [total, rate, throughput]         30000, 1000.02, 999.99
Duration      [total, attack, wait]             30s, 29.999s, 755.547µs
Latencies     [min, mean, 50, 90, 95, 99, max]  565.741µs, 772.754µs, 735.946µs, 850.164µs, 909.28µs, 1.281ms, 21.392ms
Bytes In      [total, mean]                     4770000, 159.00
Bytes Out     [total, mean]                     0, 0.00
Success       [ratio]                           100.00%
Status Codes  [code:count]                      200:30000  
Error Set:
```

## Test2: Running coffee header based routing

```text
Requests      [total, rate, throughput]         30000, 1000.04, 1000.02
Duration      [total, attack, wait]             29.999s, 29.999s, 721.16µs
Latencies     [min, mean, 50, 90, 95, 99, max]  602.268µs, 786.165µs, 766.484µs, 866.21µs, 911.525µs, 1.118ms, 19.961ms
Bytes In      [total, mean]                     4800000, 160.00
Bytes Out     [total, mean]                     0, 0.00
Success       [ratio]                           100.00%
Status Codes  [code:count]                      200:30000  
Error Set:
```

## Test3: Running coffee query based routing

```text
Requests      [total, rate, throughput]         30000, 1000.04, 1000.01
Duration      [total, attack, wait]             30s, 29.999s, 798.194µs
Latencies     [min, mean, 50, 90, 95, 99, max]  609.642µs, 800.333µs, 770.115µs, 874.412µs, 917.939µs, 1.122ms, 24.947ms
Bytes In      [total, mean]                     5040000, 168.00
Bytes Out     [total, mean]                     0, 0.00
Success       [ratio]                           100.00%
Status Codes  [code:count]                      200:30000  
Error Set:
```

## Test4: Running tea GET method based routing

```text
Requests      [total, rate, throughput]         30000, 1000.04, 1000.01
Duration      [total, attack, wait]             30s, 29.999s, 805.156µs
Latencies     [min, mean, 50, 90, 95, 99, max]  593.248µs, 770.658µs, 753.182µs, 845.407µs, 884.625µs, 1.083ms, 18.918ms
Bytes In      [total, mean]                     4710000, 157.00
Bytes Out     [total, mean]                     0, 0.00
Success       [ratio]                           100.00%
Status Codes  [code:count]                      200:30000  
Error Set:
```

## Test5: Running tea POST method based routing

```text
Requests      [total, rate, throughput]         30000, 1000.00, 999.98
Duration      [total, attack, wait]             30.001s, 30s, 831.776µs
Latencies     [min, mean, 50, 90, 95, 99, max]  586.467µs, 785.214µs, 764.72µs, 862.447µs, 907.903µs, 1.128ms, 24.053ms
Bytes In      [total, mean]                     4710000, 157.00
Bytes Out     [total, mean]                     0, 0.00
Success       [ratio]                           100.00%
Status Codes  [code:count]                      200:30000  
Error Set:
```
