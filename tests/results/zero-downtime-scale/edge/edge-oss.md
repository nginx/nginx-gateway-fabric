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

## One NGINX Pod runs per node Test Results

### Scale Up Gradually

#### Test: Send https /tea traffic

```text
Requests      [total, rate, throughput]         30000, 100.00, 100.00
Duration      [total, attack, wait]             5m0s, 5m0s, 1.471ms
Latencies     [min, mean, 50, 90, 95, 99, max]  648.039µs, 1.036ms, 1.018ms, 1.164ms, 1.222ms, 1.589ms, 23.406ms
Bytes In      [total, mean]                     4656038, 155.20
Bytes Out     [total, mean]                     0, 0.00
Success       [ratio]                           100.00%
Status Codes  [code:count]                      200:30000  
Error Set:
```

![gradual-scale-up-affinity-https-oss.png](gradual-scale-up-affinity-https-oss.png)

#### Test: Send http /coffee traffic

```text
Requests      [total, rate, throughput]         30000, 100.00, 100.00
Duration      [total, attack, wait]             5m0s, 5m0s, 1.041ms
Latencies     [min, mean, 50, 90, 95, 99, max]  624.937µs, 997.05µs, 984.826µs, 1.126ms, 1.175ms, 1.58ms, 23.248ms
Bytes In      [total, mean]                     4835938, 161.20
Bytes Out     [total, mean]                     0, 0.00
Success       [ratio]                           100.00%
Status Codes  [code:count]                      200:30000  
Error Set:
```

![gradual-scale-up-affinity-http-oss.png](gradual-scale-up-affinity-http-oss.png)

### Scale Down Gradually

#### Test: Send https /tea traffic

```text
Requests      [total, rate, throughput]         48000, 100.00, 100.00
Duration      [total, attack, wait]             8m0s, 8m0s, 1.488ms
Latencies     [min, mean, 50, 90, 95, 99, max]  628.54µs, 1.136ms, 1.077ms, 1.429ms, 1.58ms, 1.915ms, 49.244ms
Bytes In      [total, mean]                     7449590, 155.20
Bytes Out     [total, mean]                     0, 0.00
Success       [ratio]                           100.00%
Status Codes  [code:count]                      200:48000  
Error Set:
```

![gradual-scale-down-affinity-https-oss.png](gradual-scale-down-affinity-https-oss.png)

#### Test: Send http /coffee traffic

```text
Requests      [total, rate, throughput]         48000, 100.00, 100.00
Duration      [total, attack, wait]             8m0s, 8m0s, 1.379ms
Latencies     [min, mean, 50, 90, 95, 99, max]  606.914µs, 1.048ms, 1.008ms, 1.286ms, 1.416ms, 1.775ms, 49.326ms
Bytes In      [total, mean]                     7737568, 161.20
Bytes Out     [total, mean]                     0, 0.00
Success       [ratio]                           100.00%
Status Codes  [code:count]                      200:48000  
Error Set:
```

![gradual-scale-down-affinity-http-oss.png](gradual-scale-down-affinity-http-oss.png)

### Scale Up Abruptly

#### Test: Send https /tea traffic

```text
Requests      [total, rate, throughput]         12000, 100.01, 100.01
Duration      [total, attack, wait]             2m0s, 2m0s, 982.11µs
Latencies     [min, mean, 50, 90, 95, 99, max]  620.415µs, 1.073ms, 1.015ms, 1.256ms, 1.385ms, 1.801ms, 91.448ms
Bytes In      [total, mean]                     1862374, 155.20
Bytes Out     [total, mean]                     0, 0.00
Success       [ratio]                           100.00%
Status Codes  [code:count]                      200:12000  
Error Set:
```

![abrupt-scale-up-affinity-https-oss.png](abrupt-scale-up-affinity-https-oss.png)

#### Test: Send http /coffee traffic

```text
Requests      [total, rate, throughput]         12000, 100.01, 100.01
Duration      [total, attack, wait]             2m0s, 2m0s, 862.715µs
Latencies     [min, mean, 50, 90, 95, 99, max]  618.912µs, 1.042ms, 987.688µs, 1.221ms, 1.348ms, 1.761ms, 91.698ms
Bytes In      [total, mean]                     1934301, 161.19
Bytes Out     [total, mean]                     0, 0.00
Success       [ratio]                           100.00%
Status Codes  [code:count]                      200:12000  
Error Set:
```

![abrupt-scale-up-affinity-http-oss.png](abrupt-scale-up-affinity-http-oss.png)

### Scale Down Abruptly

#### Test: Send http /coffee traffic

```text
Requests      [total, rate, throughput]         12000, 100.01, 100.01
Duration      [total, attack, wait]             2m0s, 2m0s, 1.126ms
Latencies     [min, mean, 50, 90, 95, 99, max]  654.423µs, 1.119ms, 1.105ms, 1.291ms, 1.347ms, 1.472ms, 41.345ms
Bytes In      [total, mean]                     1934329, 161.19
Bytes Out     [total, mean]                     0, 0.00
Success       [ratio]                           100.00%
Status Codes  [code:count]                      200:12000  
Error Set:
```

![abrupt-scale-down-affinity-http-oss.png](abrupt-scale-down-affinity-http-oss.png)

#### Test: Send https /tea traffic

```text
Requests      [total, rate, throughput]         12000, 100.01, 100.01
Duration      [total, attack, wait]             2m0s, 2m0s, 1.24ms
Latencies     [min, mean, 50, 90, 95, 99, max]  693.654µs, 1.164ms, 1.144ms, 1.314ms, 1.367ms, 1.503ms, 41.508ms
Bytes In      [total, mean]                     1862446, 155.20
Bytes Out     [total, mean]                     0, 0.00
Success       [ratio]                           100.00%
Status Codes  [code:count]                      200:12000  
Error Set:
```

![abrupt-scale-down-affinity-https-oss.png](abrupt-scale-down-affinity-https-oss.png)

## Multiple NGINX Pods run per node Test Results

### Scale Up Gradually

#### Test: Send https /tea traffic

```text
Requests      [total, rate, throughput]         30000, 100.00, 100.00
Duration      [total, attack, wait]             5m0s, 5m0s, 973.534µs
Latencies     [min, mean, 50, 90, 95, 99, max]  597.919µs, 1.017ms, 995.861µs, 1.142ms, 1.196ms, 1.728ms, 37.377ms
Bytes In      [total, mean]                     4655986, 155.20
Bytes Out     [total, mean]                     0, 0.00
Success       [ratio]                           100.00%
Status Codes  [code:count]                      200:30000  
Error Set:
```

![gradual-scale-up-https-oss.png](gradual-scale-up-https-oss.png)

#### Test: Send http /coffee traffic

```text
Requests      [total, rate, throughput]         30000, 100.00, 100.00
Duration      [total, attack, wait]             5m0s, 5m0s, 1.058ms
Latencies     [min, mean, 50, 90, 95, 99, max]  570.318µs, 976.618µs, 959.726µs, 1.099ms, 1.149ms, 1.644ms, 34.247ms
Bytes In      [total, mean]                     4835980, 161.20
Bytes Out     [total, mean]                     0, 0.00
Success       [ratio]                           100.00%
Status Codes  [code:count]                      200:30000  
Error Set:
```

![gradual-scale-up-http-oss.png](gradual-scale-up-http-oss.png)

### Scale Down Gradually

#### Test: Send http /coffee traffic

```text
Requests      [total, rate, throughput]         96000, 100.00, 100.00
Duration      [total, attack, wait]             16m0s, 16m0s, 1.015ms
Latencies     [min, mean, 50, 90, 95, 99, max]  589.787µs, 991.259µs, 971.938µs, 1.116ms, 1.167ms, 1.476ms, 54.505ms
Bytes In      [total, mean]                     15475184, 161.20
Bytes Out     [total, mean]                     0, 0.00
Success       [ratio]                           100.00%
Status Codes  [code:count]                      200:96000  
Error Set:
```

![gradual-scale-down-http-oss.png](gradual-scale-down-http-oss.png)

#### Test: Send https /tea traffic

```text
Requests      [total, rate, throughput]         96000, 100.00, 100.00
Duration      [total, attack, wait]             16m0s, 16m0s, 1.277ms
Latencies     [min, mean, 50, 90, 95, 99, max]  616.965µs, 1.04ms, 1.013ms, 1.167ms, 1.224ms, 1.627ms, 58.245ms
Bytes In      [total, mean]                     14899205, 155.20
Bytes Out     [total, mean]                     0, 0.00
Success       [ratio]                           100.00%
Status Codes  [code:count]                      200:96000  
Error Set:
```

![gradual-scale-down-https-oss.png](gradual-scale-down-https-oss.png)

### Scale Up Abruptly

#### Test: Send https /tea traffic

```text
Requests      [total, rate, throughput]         12000, 100.01, 100.01
Duration      [total, attack, wait]             2m0s, 2m0s, 1.246ms
Latencies     [min, mean, 50, 90, 95, 99, max]  688.128µs, 1.125ms, 1.019ms, 1.169ms, 1.224ms, 1.804ms, 151.856ms
Bytes In      [total, mean]                     1862422, 155.20
Bytes Out     [total, mean]                     0, 0.00
Success       [ratio]                           100.00%
Status Codes  [code:count]                      200:12000  
Error Set:
```

![abrupt-scale-up-https-oss.png](abrupt-scale-up-https-oss.png)

#### Test: Send http /coffee traffic

```text
Requests      [total, rate, throughput]         12000, 100.01, 100.01
Duration      [total, attack, wait]             2m0s, 2m0s, 1.108ms
Latencies     [min, mean, 50, 90, 95, 99, max]  641.243µs, 1.068ms, 987.757µs, 1.13ms, 1.18ms, 1.777ms, 54.606ms
Bytes In      [total, mean]                     1934369, 161.20
Bytes Out     [total, mean]                     0, 0.00
Success       [ratio]                           100.00%
Status Codes  [code:count]                      200:12000  
Error Set:
```

![abrupt-scale-up-http-oss.png](abrupt-scale-up-http-oss.png)

### Scale Down Abruptly

#### Test: Send http /coffee traffic

```text
Requests      [total, rate, throughput]         12000, 100.01, 100.01
Duration      [total, attack, wait]             2m0s, 2m0s, 1.133ms
Latencies     [min, mean, 50, 90, 95, 99, max]  617.5µs, 1.001ms, 995.375µs, 1.14ms, 1.188ms, 1.301ms, 3.339ms
Bytes In      [total, mean]                     1934350, 161.20
Bytes Out     [total, mean]                     0, 0.00
Success       [ratio]                           100.00%
Status Codes  [code:count]                      200:12000  
Error Set:
```

![abrupt-scale-down-http-oss.png](abrupt-scale-down-http-oss.png)

#### Test: Send https /tea traffic

```text
Requests      [total, rate, throughput]         12000, 100.01, 100.01
Duration      [total, attack, wait]             2m0s, 2m0s, 1.148ms
Latencies     [min, mean, 50, 90, 95, 99, max]  679.896µs, 1.054ms, 1.038ms, 1.191ms, 1.242ms, 1.373ms, 11.905ms
Bytes In      [total, mean]                     1862399, 155.20
Bytes Out     [total, mean]                     0, 0.00
Success       [ratio]                           100.00%
Status Codes  [code:count]                      200:12000  
Error Set:
```

![abrupt-scale-down-https-oss.png](abrupt-scale-down-https-oss.png)
