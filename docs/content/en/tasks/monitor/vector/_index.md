---
title: "Using Vector with k8ssandra-operator"
linkTitle: "Vector"
weight: 6
description: "Configure Vector"
---

k8ssandra-operator provides a Vector instance that can be used to scrape logs and metrics. It's configuration is fully customizable and one can add transformers and sinks to provide the kind of solution user needs.

More information about Vector can be found in the [official documentation](https://vector.dev/docs/).

## Enabling Vector agent

Vector agent is enabled by default for Cassandra pods. To enable Vector agent for Reaper, you need to add a `.spec.reaper.telemetry` section in the `K8ssandraCluster` manifest with `.vector.enabled: true`:

```yaml
apiVersion: k8ssandra.io/v1alpha1
kind: K8ssandraCluster
metadata:
  name: test
spec:
  cassandra:
    serverVersion: 4.0.8
    telemetry:
      vector:
        enabled: true
        resources:
          requests:
            cpu: 100m
            memory: 128Mi
          limits:
            cpu: 1000m
            memory: 1Gi
```

Telemetry settings can be configured at the cluster level and then overridden at the datacenter level.

The following content will be added automatically to the vector.toml file:

```toml
[sources.systemlog]
type = "file"
include = [ "/var/log/cassandra/system.log" ]
read_from = "beginning"
fingerprint.strategy = "device_and_inode"
[sources.systemlog.multiline]
start_pattern = "^(INFO|WARN|ERROR|DEBUG|TRACE|FATAL)"
condition_pattern = "^(INFO|WARN|ERROR|DEBUG|TRACE|FATAL)"
mode = "halt_before"
timeout_ms = 10000

[transforms.parse_cassandra_log]
type = "remap"
inputs = [ "systemlog" ]
source = '''
del(.source_type)
. |= parse_groks!(.message, patterns: [
  "%{LOGLEVEL:loglevel}\\s+\\[(?<thread>((.+)))\\]\\s+%{TIMESTAMP_ISO8601:timestamp}\\s+%{JAVACLASS:class}:%{NUMBER:line}\\s+-\\s+(?<message>(.+\\n?)+)",

[sources.cassandra_metrics_raw]
type = "prometheus_scrape"
endpoints = [ "http://localhost:{{ .ScrapePort }}" ]
scrape_interval_secs = {{ .ScrapeInterval }}

[transforms.cassandra_metrics]
type = "remap"
inputs = ["cassandra_metrics_raw"]
source = '''
namespace, err = get_env_var("NAMESPACE")
if err == null {
  .namespace = namespace
}
'''


[sinks.console_output]
type = "console"
inputs = ["cassandra_metrics"]
target = "stdout"
[sinks.console_output.encoding]
codec = "json"    


[sinks.prometheus]
type = "prometheus_exporter"
inputs = ["cassandra_metrics"]

[sinks.console_log]
type = "console"
inputs = ["systemlog"]
target = "stdout"
encoding.codec = "text"
```

The default options are always added to the configuration, but one may override them and if not used, they're automatically cleaned up (see next section).  
The `cassandra_metrics` transform adds the namespace of the datacenter to the exposed metrics and should be used as the input for any transform or sink that would modify or route the metrics to a remote system.

## Automated cleanup of unused sources

If there are sources and transformers which are not used by any sinks, the operator will remove those when deploying the configuration. Thus, there's no need to remove the default provided parsing or metrics scraping - they will not consume any resources if there's no sink attached to them. 

## Predefined Vector sources

Metrics sources are predefined in the Vector configuration for Cassandra and Reaper. These sources are named `cassandra_metrics` and `reaper_metrics` respectively.
They can be used as input in custom components added through configuration.

`systemlog` input is defined as the default source for Cassandra logs.

We provide the `parse_cassandra_log` transform out of the box because it's likely to be a common need for users who ship the logs to a remote system such as Grafana Loki; however by default we don't use it and will be filtered out unless it's referenced by a custom transform/sink.
This transform will parse the Cassandra logs and extract the log level, thread, timestamp, class, line and message fields. It will also remove the `source_type` field which is added by the `systemlog` source.

## Medusa metrics

When Medusa is deployed, the operator enables Medusa's Prometheus metrics endpoint and the Vector agent scrapes it, so a sink reading `cassandra_metrics` also receives the Medusa metrics. These include the commit log archiver metrics (`medusa_commitlog_archiver_*`) and the Python process metrics of the Medusa container (`process_*`, `python_*`).

The scrape is defined by the `medusa_metrics_raw` source. The `medusa_metrics` transform adds the `container` tag, set to `medusa`, and the `pod_name`, `cluster`, `datacenter` and `rack` tags, and feeds the `cassandra_metrics` transform. To drop the Python process metrics and keep the Medusa ones, filter on these tags in your own transform:

```yaml
cassandra:
  telemetry:
    vector:
      enabled: true
      components:
        transforms:
          - name: without_medusa_process_metrics
            type: filter
            inputs:
              - cassandra_metrics
            config: |
              condition = '.tags.container != "medusa" || starts_with(string!(.name), "medusa_")'
        sinks:
          - name: console_output
            type: console
            inputs:
              - without_medusa_process_metrics
            config: |
              [sinks.console_output.encoding]
              codec = "json"
```

The endpoint listens on port 9500, which can be changed with `spec.medusa.serviceProperties.metricsPort`. It serves plain HTTP unless `spec.medusa.serviceProperties.metricsTLS` is set to `true`. With `metricsTLS`, the endpoint uses mutual TLS with the Medusa gRPC certificates from `spec.medusa.serviceProperties.encryption`, which must then be set: Medusa serves the certificate from `serverSecretName`, and Vector presents the one from `clientSecretName`. As with the operator's gRPC connections to Medusa, Vector checks the certificate chain but not the hostname.

```yaml
spec:
  medusa:
    serviceProperties:
      metricsTLS: true
      encryption:
        serverSecretName: medusa-server-certs
        clientSecretName: medusa-client-certs
```

The port must not be the Medusa gRPC port, nor a port used by another container of the Cassandra pod.

To stop Vector from scraping Medusa, define your own source named `medusa_metrics_raw`: user components take precedence over the defaults with the same name.

Without Vector, the endpoint can be scraped on `<pod IP>:9500/metrics` (the `metrics` port of the `medusa` container). With `metricsTLS`, it is served over https and requires a client certificate signed by the CA of the Medusa gRPC certificates.

## Custom Vector configuration

To customize the Vector configuration, you can add [sources](https://vector.dev/docs/reference/configuration/sources/), [transforms](https://vector.dev/docs/reference/configuration/transforms/) and [sinks](https://vector.dev/docs/reference/configuration/sinks/) in a semi-structured way under `.spec.cassandra.telemetry.vector.components` and `.spec.reaper.telemetry.vector.components`:

```yaml
cassandra:  
  telemetry:
      vector:
        enabled: true
        components:
          sinks:
            - name: console_output
              type: console
              inputs:
                - cassandra_metrics
              config: |
                target = "stdout"
                [sinks.console_output.encoding]
                codec = "json"
        scrapeInterval: 30s
        resources:
          requests:
            cpu: 1000m
            memory: 1Gi
          limits:
            memory: 2Gi
```

The above configuration should display the scraped Cassandra metrics in json format in the output of the vector-agent container:

```
{"name":"org_apache_cassandra_metrics_table_bloom_filter_off_heap_memory_used","tags":{"cluster":"Weird Cluster Name","datacenter":"dc1","host":"95c50ce3-2c91-46bb-9500-536f0959241b","instance":"10.244.2.8","keyspace":"system","rack":"default","table":"view_builds_in_progress"},"timestamp":"2023-02-02T10:28:08.670070700Z","kind":"absolute","gauge":{"value":0.0}}
{"name":"org_apache_cassandra_metrics_table_bloom_filter_off_heap_memory_used","tags":{"cluster":"Weird Cluster Name","datacenter":"dc1","host":"95c50ce3-2c91-46bb-9500-536f0959241b","instance":"10.244.2.8","keyspace":"system_traces","rack":"default","table":"sessions"},"timestamp":"2023-02-02T10:28:08.670070700Z","kind":"absolute","gauge":{"value":0.0}}
{"name":"org_apache_cassandra_metrics_table_bloom_filter_off_heap_memory_used","tags":{"cluster":"Weird Cluster Name","datacenter":"dc1","host":"95c50ce3-2c91-46bb-9500-536f0959241b","instance":"10.244.2.8","keyspace":"system","rack":"default","table":"local"},"timestamp":"2023-02-02T10:28:08.670070700Z","kind":"absolute","gauge":{"value":8.0}}
{"name":"org_apache_cassandra_metrics_table_bloom_filter_off_heap_memory_used","tags":{"cluster":"Weird Cluster Name","datacenter":"dc1","host":"95c50ce3-2c91-46bb-9500-536f0959241b","instance":"10.244.2.8","keyspace":"system_schema","rack":"default","table":"indexes"},"timestamp":"2023-02-02T10:28:08.670070700Z","kind":"absolute","gauge":{"value":8.0}}
{"name":"org_apache_cassandra_metrics_table_bloom_filter_off_heap_memory_used","tags":{"cluster":"Weird Cluster Name","datacenter":"dc1","host":"95c50ce3-2c91-46bb-9500-536f0959241b","instance":"10.244.2.8","keyspace":"system_auth","rack":"default","table":"network_permissions"},"timestamp":"2023-02-02T10:28:08.670070700Z","kind":"absolute","gauge":{"value":0.0}}
```

As an another example, to output the logs as json to the console, one could modify the configuration to following:

```yaml
cassandra:  
  telemetry:
      vector:
        enabled: true
        components:
          sinks:
            - name: console_output
              type: console
              inputs:
                - parse_cassandra_log
              config: |
                target = "stdout"
                [sinks.console_output.encoding]
                codec = "json"
        scrapeInterval: 30s
        resources:
          requests:
            cpu: 1000m
            memory: 1Gi
          limits:
            memory: 2Gi
```

Should you provide no custom configuration, the default should create the following ConfigMap:

```yaml
apiVersion: v1
kind: ConfigMap
metadata:
  name: test-cass-vector
  namespace: k8ssandra-operator
data:
  vector.toml: |
    [sources.systemlog]
    type = "file"
    include = [ "/var/log/cassandra/system.log" ]
    read_from = "beginning"
    fingerprint.strategy = "device_and_inode
    [sources.systemlog.multiline]
    start_pattern = "^(INFO|WARN|ERROR|DEBUG|TRACE|FATAL)"
    condition_pattern = "^(INFO|WARN|ERROR|DEBUG|TRACE|FATAL)"
    mode = "halt_before"
    timeout_ms = 10000

    [sinks.console]
    type = "console"
    inputs = ["systemlog"]
    target = "stdout"
    encoding.codec = "text"
```

## Environment variables

Environment variables for the Vector agent go in `.vector.env`, with the same syntax as a container's `env`. They are set on the Vector container of the Cassandra pods (`server-system-logger`) and of the Reaper pod (`reaper-vector-agent`), and are merged with the variables already on that container: a variable with the same name is replaced. Like the other telemetry settings, `env` can be set at the cluster level and overridden by name at the datacenter level.

In the Cassandra pods, `POD_NAME`, `NODE_NAME`, `CLUSTER_NAME`, `DATACENTER_NAME`, `RACK_NAME` and `NAMESPACE` are set by cass-operator and used by the generated Vector configuration, so these names are ignored in `.vector.env`.

```yaml
spec:
  cassandra:
    telemetry:
      vector:
        enabled: true
        env:
          - name: VECTOR_LOG
            value: debug
  reaper:
    telemetry:
      vector:
        enabled: true
        env:
          - name: VECTOR_LOG
            value: debug
```

### Restricting Vector to TLS 1.3

Vector has no option of its own to set the minimum TLS version. It uses OpenSSL, so an OpenSSL configuration file with `MinProtocol = TLSv1.3`, pointed to by the `OPENSSL_CONF` environment variable, makes Vector refuse TLS 1.2. This needs Vector 0.64.0 or newer, which is the first version that accepts TLS 1.3 on its TLS sources.

The `system-logger` image ships such a file at `/etc/system-logger/openssl-tls13.cnf`, together with Vector 0.64.0, starting with the image built from [k8ssandra/cass-operator#1072](https://github.com/k8ssandra/cass-operator/pull/1072). With that image or a later one, only `OPENSSL_CONF` has to be set:

```yaml
spec:
  cassandra:
    telemetry:
      vector:
        enabled: true
        env:
          - name: OPENSSL_CONF
            value: /etc/system-logger/openssl-tls13.cnf
  reaper:
    telemetry:
      vector:
        enabled: true
        env:
          - name: OPENSSL_CONF
            value: /etc/system-logger/openssl-tls13.cnf
```

The setting applies to every TLS connection the Vector process makes, both on its sources and on its sinks, including the scrape of Medusa's metrics endpoint when `metricsTLS` is enabled. Every endpoint Vector connects to over TLS must therefore accept TLS 1.3.

Check the path: if `OPENSSL_CONF` points to a file that does not exist, Vector starts without an error and still accepts TLS 1.2.

If the Vector image in use does not ship the file, it can be mounted into the `server-system-logger` container of the Cassandra pods and `OPENSSL_CONF` pointed at it. The Reaper pod has no setting to mount extra volumes into its Vector container, so there the file has to be in the image set with `.vector.image`.
