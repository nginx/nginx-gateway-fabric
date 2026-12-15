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

## One NGINX Pod runs per node Test Results

### Scale Up Gradually

#### Test: Send https /tea traffic

```text
Requests      [total, rate, throughput]         30000, 100.00, 100.00
Duration      [total, attack, wait]             5m0s, 5m0s, 1.114ms
Latencies     [min, mean, 50, 90, 95, 99, max]  680.948µs, 1.084ms, 1.054ms, 1.225ms, 1.296ms, 1.769ms, 26.343ms
Bytes In      [total, mean]                     4656050, 155.20
Bytes Out     [total, mean]                     0, 0.00
Success       [ratio]                           100.00%
Status Codes  [code:count]                      200:30000  
Error Set:
```

![gradual-scale-up-affinity-https-oss.png](gradual-scale-up-affinity-https-oss.png)

#### Test: Send http /coffee traffic

```text
Requests      [total, rate, throughput]         30000, 100.00, 100.00
Duration      [total, attack, wait]             5m0s, 5m0s, 1.167ms
Latencies     [min, mean, 50, 90, 95, 99, max]  590.591µs, 1.025ms, 1.004ms, 1.163ms, 1.223ms, 1.685ms, 27.481ms
Bytes In      [total, mean]                     4835866, 161.20
Bytes Out     [total, mean]                     0, 0.00
Success       [ratio]                           100.00%
Status Codes  [code:count]                      200:30000  
Error Set:
```

![gradual-scale-up-affinity-http-oss.png](gradual-scale-up-affinity-http-oss.png)

### Scale Down Gradually

#### Test: Send http /coffee traffic

```text
Requests      [total, rate, throughput]         48000, 100.00, 100.00
Duration      [total, attack, wait]             8m0s, 8m0s, 975.45µs
Latencies     [min, mean, 50, 90, 95, 99, max]  633.452µs, 1.063ms, 1.037ms, 1.208ms, 1.276ms, 1.623ms, 67.87ms
Bytes In      [total, mean]                     7737702, 161.20
Bytes Out     [total, mean]                     0, 0.00
Success       [ratio]                           100.00%
Status Codes  [code:count]                      200:48000  
Error Set:
```

![gradual-scale-down-affinity-http-oss.png](gradual-scale-down-affinity-http-oss.png)

#### Test: Send https /tea traffic

```text
Requests      [total, rate, throughput]         48000, 100.00, 100.00
Duration      [total, attack, wait]             8m0s, 8m0s, 972.879µs
Latencies     [min, mean, 50, 90, 95, 99, max]  685.034µs, 1.122ms, 1.084ms, 1.275ms, 1.349ms, 1.79ms, 67.327ms
Bytes In      [total, mean]                     7449664, 155.20
Bytes Out     [total, mean]                     0, 0.00
Success       [ratio]                           100.00%
Status Codes  [code:count]                      200:48000  
Error Set:
```

![gradual-scale-down-affinity-https-oss.png](gradual-scale-down-affinity-https-oss.png)

### Scale Up Abruptly

#### Test: Send https /tea traffic

```text
Requests      [total, rate, throughput]         12000, 100.01, 100.01
Duration      [total, attack, wait]             2m0s, 2m0s, 1.208ms
Latencies     [min, mean, 50, 90, 95, 99, max]  706.28µs, 1.091ms, 1.041ms, 1.188ms, 1.247ms, 1.66ms, 87.89ms
Bytes In      [total, mean]                     1862327, 155.19
Bytes Out     [total, mean]                     0, 0.00
Success       [ratio]                           100.00%
Status Codes  [code:count]                      200:12000  
Error Set:
```

![abrupt-scale-up-affinity-https-oss.png](abrupt-scale-up-affinity-https-oss.png)

#### Test: Send http /coffee traffic

```text
Requests      [total, rate, throughput]         12000, 100.01, 100.01
Duration      [total, attack, wait]             2m0s, 2m0s, 1.131ms
Latencies     [min, mean, 50, 90, 95, 99, max]  652.098µs, 1.047ms, 1.009ms, 1.155ms, 1.212ms, 1.663ms, 103.873ms
Bytes In      [total, mean]                     1934340, 161.19
Bytes Out     [total, mean]                     0, 0.00
Success       [ratio]                           100.00%
Status Codes  [code:count]                      200:12000  
Error Set:
```

![abrupt-scale-up-affinity-http-oss.png](abrupt-scale-up-affinity-http-oss.png)

### Scale Down Abruptly

#### Test: Send https /tea traffic

```text
Requests      [total, rate, throughput]         12000, 100.01, 100.01
Duration      [total, attack, wait]             2m0s, 2m0s, 1.098ms
Latencies     [min, mean, 50, 90, 95, 99, max]  727.406µs, 1.067ms, 1.048ms, 1.196ms, 1.249ms, 1.397ms, 38.032ms
Bytes In      [total, mean]                     1862355, 155.20
Bytes Out     [total, mean]                     0, 0.00
Success       [ratio]                           100.00%
Status Codes  [code:count]                      200:12000  
Error Set:
```

![abrupt-scale-down-affinity-https-oss.png](abrupt-scale-down-affinity-https-oss.png)

#### Test: Send http /coffee traffic

```text
Requests      [total, rate, throughput]         12000, 100.01, 100.01
Duration      [total, attack, wait]             2m0s, 2m0s, 1.058ms
Latencies     [min, mean, 50, 90, 95, 99, max]  646.623µs, 1.023ms, 1.011ms, 1.157ms, 1.212ms, 1.361ms, 39.3ms
Bytes In      [total, mean]                     1934365, 161.20
Bytes Out     [total, mean]                     0, 0.00
Success       [ratio]                           100.00%
Status Codes  [code:count]                      200:12000  
Error Set:
```

![abrupt-scale-down-affinity-http-oss.png](abrupt-scale-down-affinity-http-oss.png)

## Multiple NGINX Pods run per node Test Results

### Scale Up Gradually

#### Test: Send https /tea traffic

```text
Requests      [total, rate, throughput]         30000, 100.00, 100.00
Duration      [total, attack, wait]             5m0s, 5m0s, 1.09ms
Latencies     [min, mean, 50, 90, 95, 99, max]  664.035µs, 1.106ms, 1.07ms, 1.268ms, 1.346ms, 1.947ms, 37.231ms
Bytes In      [total, mean]                     4656019, 155.20
Bytes Out     [total, mean]                     0, 0.00
Success       [ratio]                           100.00%
Status Codes  [code:count]                      200:30000  
Error Set:
```

![gradual-scale-up-https-oss.png](gradual-scale-up-https-oss.png)

#### Test: Send http /coffee traffic

```text
Requests      [total, rate, throughput]         30000, 100.00, 100.00
Duration      [total, attack, wait]             5m0s, 5m0s, 1.204ms
Latencies     [min, mean, 50, 90, 95, 99, max]  557.091µs, 958.171µs, 934.337µs, 1.101ms, 1.17ms, 1.712ms, 12.1ms
Bytes In      [total, mean]                     4836089, 161.20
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
Duration      [total, attack, wait]             16m0s, 16m0s, 927.165µs
Latencies     [min, mean, 50, 90, 95, 99, max]  628.807µs, 1.068ms, 1.024ms, 1.184ms, 1.246ms, 1.671ms, 195.303ms
Bytes In      [total, mean]                     15475246, 161.20
Bytes Out     [total, mean]                     0, 0.00
Success       [ratio]                           100.00%
Status Codes  [code:count]                      200:96000  
Error Set:
```

![gradual-scale-down-http-oss.png](gradual-scale-down-http-oss.png)

#### Test: Send https /tea traffic

```text
Requests      [total, rate, throughput]         96000, 100.00, 100.00
Duration      [total, attack, wait]             16m0s, 16m0s, 1.325ms
Latencies     [min, mean, 50, 90, 95, 99, max]  694.818µs, 1.118ms, 1.063ms, 1.229ms, 1.296ms, 1.799ms, 126.066ms
Bytes In      [total, mean]                     14899316, 155.20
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
Duration      [total, attack, wait]             2m0s, 2m0s, 1.034ms
Latencies     [min, mean, 50, 90, 95, 99, max]  678.059µs, 1.199ms, 1.029ms, 1.179ms, 1.238ms, 1.786ms, 181.79ms
Bytes In      [total, mean]                     1862405, 155.20
Bytes Out     [total, mean]                     0, 0.00
Success       [ratio]                           100.00%
Status Codes  [code:count]                      200:12000  
Error Set:
```

![abrupt-scale-up-https-oss.png](abrupt-scale-up-https-oss.png)

#### Test: Send http /coffee traffic

```text
Requests      [total, rate, throughput]         12000, 100.01, 100.01
Duration      [total, attack, wait]             2m0s, 2m0s, 1.023ms
Latencies     [min, mean, 50, 90, 95, 99, max]  659.893µs, 1.12ms, 997.051µs, 1.149ms, 1.214ms, 1.774ms, 182.969ms
Bytes In      [total, mean]                     1934377, 161.20
Bytes Out     [total, mean]                     0, 0.00
Success       [ratio]                           100.00%
Status Codes  [code:count]                      200:12000  
Error Set:
```

![abrupt-scale-up-http-oss.png](abrupt-scale-up-http-oss.png)

### Scale Down Abruptly

#### Test: Send https /tea traffic

```text
Requests      [total, rate, throughput]         12000, 100.01, 100.01
Duration      [total, attack, wait]             2m0s, 2m0s, 1.2ms
Latencies     [min, mean, 50, 90, 95, 99, max]  732.512µs, 1.083ms, 1.067ms, 1.208ms, 1.26ms, 1.404ms, 13.387ms
Bytes In      [total, mean]                     1862367, 155.20
Bytes Out     [total, mean]                     0, 0.00
Success       [ratio]                           100.00%
Status Codes  [code:count]                      200:12000  
Error Set:
```

![abrupt-scale-down-https-oss.png](abrupt-scale-down-https-oss.png)

#### Test: Send http /coffee traffic

```text
Requests      [total, rate, throughput]         12000, 100.01, 100.01
Duration      [total, attack, wait]             2m0s, 2m0s, 1.204ms
Latencies     [min, mean, 50, 90, 95, 99, max]  632.351µs, 1.023ms, 1.016ms, 1.154ms, 1.201ms, 1.347ms, 6.613ms
Bytes In      [total, mean]                     1934384, 161.20
Bytes Out     [total, mean]                     0, 0.00
Success       [ratio]                           100.00%
Status Codes  [code:count]                      200:12000  
Error Set:
```

![abrupt-scale-down-http-oss.png](abrupt-scale-down-http-oss.png)
