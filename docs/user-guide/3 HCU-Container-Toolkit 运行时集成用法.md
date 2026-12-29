# 3 HCU-Container-Toolkit 运行时集成用法

## 3.1 在 Docker 容器中挂载 HCU 设备

### 3.1.1 配置写入

HCU Container Toolkit 安装完成后，已经自动执行了针对 Docker 配置调整的命令，因此，仅需重启 Docker 服务即可。

```bash
systemctl daemon-reload
systemctl restart docker
```

### 3.1.2 运行时集成

若需启用 RDMA 网络，可通过`-e`设置`HCU_MOFED=enabled`

#### 3.1.2.1 使用环境变量挂载整卡

通过`-e`设置`HCU_VISIBLE_DEVICES`环境变量，支持`all`、物理卡索引（例如`0`、`0,1`、`0-3`）、设备 UUID 和 PCI BDF（例如`0000:07:00.0`）。多个选择项以逗号分隔。

容器设置了`ROCM_VERSION`，且未指定整卡或虚拟卡设备变量时，默认请求全部物理卡。整卡与虚拟卡的使用规则参见 3.1.2.6。

- 挂载所有 HCU

```bash
docker run -it -e HCU_VISIBLE_DEVICES=all <IMAGE>
```

- 挂载单个 HCU

```bash
docker run -it -e HCU_VISIBLE_DEVICES=0 <IMAGE>
```

- 挂载多个 HCU

```bash
docker run -it -e HCU_VISIBLE_DEVICES=0,1 <IMAGE>
```

- 按 PCI BDF 挂载整卡

```bash
docker run -it -e HCU_VISIBLE_DEVICES=0000:07:00.0 <IMAGE>
```

#### 3.1.2.2 使用 CDI 方式挂载整卡

> [!TIP]  
> 需 Docker 25.0+版本支持

此方式需要生成 CDI spec 文件，并配置启用 CDI。

```bash
hcu-ctk cdi generate --output=/etc/cdi/hcu.yaml
hcu-ctk runtime configure --runtime=docker --set-as-default --cdi.enabled
systemctl restart docker
```

可通过如下命令查看已生成的 CDI 设备。

```bash
hcu-ctk cdi list
```

通过`--device`指定 HCU 设备，其值可为节点所有 HCU（`hygon.com/hcu=all`）、单个 HCU（例如`hygon.com/hcu=0`或`hygon.com/hcu=hcu-T6T8290017030301`）。

- 挂载所有 HCU

```bash
docker run -it --device hygon.com/hcu=all <IMAGE>
```

- 挂载单个 HCU

```bash
docker run -it --device hygon.com/hcu=0 <IMAGE>
```

- 挂载多个 HCU

```bash
docker run -it --device hygon.com/hcu=0 --device hygon.com/hcu=1 <IMAGE>
```

#### 3.1.2.3 使用--gpus 挂载整卡

> [!TIP]  
> 需 Docker 19.0+版本支持

`--gpus`参数的值可以为节点全部 HCU（all）、单个 HCU（写法为`device=0`）、多个 HCU（写法为`'"device=0,2"'`）、指定 HCU 的个数（例如 2）。

- 挂载所有 HCU

```bash
docker run -it --gpus all <IMAGE>
```

- 挂载单个 HCU

```bash
docker run -it --gpus 1 <IMAGE>
docker run -it --gpus device=0 <IMAGE>
```

- 挂载多个 HCU

```bash
docker run -it --gpus 2 <IMAGE>
docker run -it --gpus '"device=0,1"' <IMAGE>
```

#### 3.1.2.4 使用环境变量挂载已切分虚拟卡

> [!TIP]  
> 虚拟卡创建、销毁等操作可参考[开发者社区文档](https://developer.sourcefind.cn/document/9169ef18-c10d-11f0-b077-0242ac150003?id=b782480c-e235-11f0-b9e4-0242ac150003)

通过 `-e` 设置 `VHCU_VISIBLE_DEVICES` 环境变量，变量值可为节点单个 vHCU（例如 `0`）、多个 vHCU（例如 `0,4`）。

- 挂载单个 vHCU

```bash
docker run -it -e VHCU_VISIBLE_DEVICES=0 <IMAGE>
```

- 挂载多个 vHCU

```bash
# 不可同时挂载同一物理卡切分出来的 vHCU
docker run -it -e VHCU_VISIBLE_DEVICES=0,4 <IMAGE>
```

#### 3.1.2.5 使用环境变量动态切分并挂载虚拟卡

> [!TIP]  
> 该能力要求 root 权限、DTK 驱动版本 ≥ 6.2.26、legacy 运行时模式（默认）。可先执行 `hcu-ctk vhcu check` 自检，参见文档 4 的 4.7 章节

通过`-e`设置`HCU_VHCU_MEM`和`HCU_VHCU_CORES`环境变量，由 Toolkit 在容器启动时自动完成虚拟卡的切分与挂载，回收时机见下方行为说明。相关环境变量含义如下：

| 变量 | 含义 | 取值 | 必填 |
| --- | --- | --- | --- |
| `HCU_VHCU_MEM` | 虚拟卡显存 | 正整数，单位 MiB | 是 |
| `HCU_VHCU_CORES` | 虚拟卡算力占比 | 0–100 整数；未设置或为`0`表示只切显存、共享 CU | 否 |
| `HCU_VHCU_DEVICE` | 指定一张物理卡 | 单个非负整数索引，例如`0`；不支持`0,1`、`all`、BDF 等写法 | 否，未设置则自动选择 |

- 同时指定算力和显存

```bash
docker run -it --rm -e HCU_VHCU_CORES=30 -e HCU_VHCU_MEM=8192 <IMAGE>
```

- 只切显存（共享算力）

```bash
docker run -it --rm -e HCU_VHCU_MEM=8192 <IMAGE>
```

- 指定物理卡索引

```bash
docker run -it --rm -e HCU_VHCU_CORES=30 -e HCU_VHCU_MEM=8192 -e HCU_VHCU_DEVICE=0 <IMAGE>
```

行为说明：

- **选卡**：未指定物理卡时，自动选择分配后剩余显存最少的卡，剩余显存相同时选择索引较小的卡。存在整卡预约的卡不参与分配，与该卡为`shared`或`exclusive`无关。
- **算力换算**：算力占比按`ceil(占比 × 该卡 CU 数 / 100)`换算为虚拟卡 CU 数。
- **整卡请求**：通过剩余容量检查后，占比为`100`且显存不小于该卡总容量时，直接挂载整卡，不再创建虚拟卡，仍需通过整卡准入检查。
- **互斥**：上述变量不能与非空的`HCU_VISIBLE_DEVICES`、`NVIDIA_VISIBLE_DEVICES`、`VHCU_VISIBLE_DEVICES`、`MIG_VISIBLE_DEVICES`或`swarm-resource`指定的设备请求（默认`DOCKER_RESOURCE_HCU`）同时使用，也不能与 HAMi 模式的 Device Plugin 同时使用，否则容器创建失败。
- **数量限制**：每个容器最多动态申请一张虚拟卡；每张物理卡最多 4 张虚拟卡（含管理员预切分的实例）。
- **回收**：Docker 在容器停止时即删除运行实例，虚拟卡随之自动销毁；containerd、Podman 等运行时的回收钩子在容器**删除**时触发，容器仅退出而未删除时虚拟卡会保留（再次启动该容器会复用同一张虚拟卡），执行`--rm`或删除容器后才会回收。无法确认时可执行`hcu-ctk vhcu gc`兜底，参见文档 4 的 4.7 章节。

相关配置位于`/etc/hcu-container-runtime/config.toml`，一般无需调整：

```toml
[hcu-container-runtime.vhcu]
enabled = true                 # 关闭后拒绝新的动态切分请求
max-vhcu-per-card = 4           # 每张物理卡的虚拟卡数量上限，取值 1–4
```

若主机安装了多套 DTK（例如`/opt/hyhal`与`/opt/rocm`并存），可通过`hysmi-path`显式指定 hy-smi 路径，避免命令行工具与容器运行时解析到不同的二进制。

```bash
hcu-ctk config --set hcu-container-runtime.vhcu.hysmi-path=/opt/hyhal/bin/hy-smi -i
```

`HCU_VHCU_DEVICE`使用`hy-smi virtual --show-device-info`中的物理卡编号，可结合`hcu-ctk vhcu status`的`DEVICE`和`PCI BUS ID`列确认目标卡。

> [!WARNING]  
> 使用动态切分期间，不要在同一宿主机上并发执行管理员切分命令，或通过 Device Plugin 等其他方式分配同一批虚拟卡，否则可能导致分配冲突。

#### 3.1.2.6 整卡与虚拟卡的使用规则

以下规则适用于通过 HCU Container Runtime 的 legacy 模式创建的容器，Docker、Containerd 和 Podman 的规则相同。

- 父卡存在任意 vHCU 时，整卡请求失败，包括管理员预切分但尚未挂载的实例。存在虚拟卡访问预约或保留的动态归属记录时，也不能申请整卡。
- 父卡存在整卡预约时，不能动态切分或挂载该卡上的 vHCU。此限制不受 HCU Tracker 启用状态及`shared/exclusive`策略影响。
- 一次请求多张整卡时，任一选择项无效或任一卡不满足条件，整个请求失败，不保留部分预约。`all`及默认请求全部卡时，不会自动跳过不满足条件的卡。
- 整卡请求成功后，即使容器内尚未运行计算任务，也会保留整卡预约。因此，默认请求全部卡的容器会阻止其他容器在这些卡上动态切分。需要混合使用时，应显式指定整卡范围；不需要设备时，可设置`HCU_VISIBLE_DEVICES=none`。
- 整卡和静态 vHCU 挂载也需要通过`hy-smi`检查虚拟卡状态。找不到命令、查询失败或结果无法解析时，容器创建失败；仅在驱动明确不支持`virtual`命令时，允许整卡请求继续。可按 3.1.2.5 配置`hysmi-path`；关闭动态切分开关不会关闭该检查。

使用前可执行以下命令，查看卡的准入状态与虚拟卡资源：

```bash
hcu-ctk hcu-tracker status
hcu-ctk vhcu status
```

整卡环境变量的数字索引按物理卡 PCI BDF 排序；`hcu-tracker`配置命令使用驱动 HCU 枚举编号，可能包含 XCP 分区；`HCU_VHCU_DEVICE`使用`hy-smi`物理卡编号。三者不保证一致。多卡或分区环境应核对 PCI BDF，并优先使用`hcu-ctk hcu-tracker <PCI BDF> shared|exclusive`配置整卡策略。准入与挂载使用同一份 PCI BDF 解析结果。

> [!WARNING]
> CDI 方式挂载设备不经过上述准入检查，也不登记这些访问预约。不要依赖 HCU Tracker 约束 CDI 容器；同一批物理卡上的 CDI 与 legacy 请求应由外部调度统一分配。动态切分不支持 CDI 模式。

## 3.2 在 Containerd 容器中挂载 HCU 设备

### 3.2.1 配置写入

执行如下命令，相关配置会写入到`/etc/containerd/config.toml`中。

```bash
hcu-ctk runtime configure --runtime=containerd --set-as-default
systemctl daemon-reload
systemctl restart containerd
```

### 3.2.2 运行时集成

> [!TIP]  
> Linux 普通用户需使用 sudo 提升权限运行容器

若需启用 RDMA 网络，可通过-e 设置 HCU_MOFED=enabled

#### 3.2.2.1 使用环境变量挂载整卡

通过`-e`设置`HCU_VISIBLE_DEVICES`环境变量，支持`all`、物理卡索引、索引范围、设备 UUID 和 PCI BDF。容器设置了`ROCM_VERSION`，且未指定整卡或虚拟卡设备变量时，默认请求全部物理卡。选择方式与准入规则参见 3.1.2.1 和 3.1.2.6。

- 挂载所有 HCU

```bash
nerdctl run -it --runtime hcu-container-runtime -e HCU_VISIBLE_DEVICES=all <IMAGE>
```

- 挂载单个 HCU

```bash
nerdctl run -it --runtime hcu-container-runtime -e HCU_VISIBLE_DEVICES=0 <IMAGE>
```

- 挂载多个 HCU

```bash
nerdctl run -it --runtime hcu-container-runtime -e HCU_VISIBLE_DEVICES=0,1 <IMAGE>
```

#### 3.2.2.2 使用 CDI 方式挂载整卡

> [!TIP]  
> 需 Containerd 1.7+版本支持

此方式需要生成 CDI spec 文件，并确保配置中启用 CDI。

```bash
hcu-ctk cdi generate --output=/etc/cdi/hcu.yaml
# Containerd 2.0+ 版本已默认启用 CDI
hcu-ctk runtime configure --runtime=containerd --set-as-default --cdi.enabled
```

可通过如下命令查看已生成的 CDI 设备。

```bash
hcu-ctk cdi list
```

通过`--device`指定 HCU 设备，其值可为节点所有 HCU（`hygon.com/hcu=all`）、单个 HCU（例如`hygon.com/hcu=0`或`hygon.com/hcu=hcu-T6T8290017030301`）

- 挂载所有 HCU

```bash
nerdctl run -it --runtime hcu-container-runtime --device hygon.com/hcu=all <IMAGE>
```

- 挂载单个 HCU

```bash
nerdctl run -it --runtime hcu-container-runtime --device hygon.com/hcu=0 <IMAGE>
```

- 挂载多个 HCU

```bash
nerdctl run -it --runtime hcu-container-runtime --device hygon.com/hcu=0 --device hygon.com/hcu=1 <IMAGE>
```

#### 3.2.2.3 使用环境变量挂载已切分虚拟卡

> [!TIP]  
> 虚拟卡创建、销毁等操作可参考[开发者社区文档](https://developer.sourcefind.cn/document/9169ef18-c10d-11f0-b077-0242ac150003?id=b782480c-e235-11f0-b9e4-0242ac150003)

通过 `-e` 设置 `VHCU_VISIBLE_DEVICES` 环境变量，变量值可为节点单个 vHCU（例如 `0`）、多个 vHCU（例如 `0,4`）。挂载条件和共享规则参见 3.1.2.4。

- 挂载单个 vHCU

```bash
nerdctl run -it --runtime hcu-container-runtime -e VHCU_VISIBLE_DEVICES=0 <IMAGE>
```

- 挂载多个 vHCU

```bash
# 不可同时挂载同一物理卡切分出来的 vHCU
nerdctl run -it --runtime hcu-container-runtime -e VHCU_VISIBLE_DEVICES=0,4 <IMAGE>
```

#### 3.2.2.4 使用环境变量动态切分并挂载虚拟卡

环境变量含义、取值及行为说明参见 3.1.2.5，将示例中的 docker 命令替换为 nerdctl 即可，注意需通过`--runtime`指定 HCU Runtime。

```bash
nerdctl run -it --rm --runtime hcu-container-runtime -e HCU_VHCU_CORES=30 -e HCU_VHCU_MEM=8192 <IMAGE>
```

> [!TIP]  
> containerd 的回收钩子在容器删除时触发，建议使用`--rm`；若容器仅退出而未删除，虚拟卡会保留，可执行`hcu-ctk vhcu gc`兜底。

## 3.3 在 Podman 容器中挂载 HCU 设备

### 3.3.1 配置写入

执行如下命令，相关配置会写入到`/etc/containers/containers.conf`中。

```bash
hcu-ctk runtime configure --runtime=podman --set-as-default
```

### 3.3.2 运行时集成

> [!TIP]  
> Linux 普通用户需使用 sudo 提升权限运行容器

若需启用 RDMA 网络，可通过-e 设置 HCU_MOFED=enabled

#### 3.3.2.1 使用环境变量挂载整卡

通过`-e`设置`HCU_VISIBLE_DEVICES`环境变量，支持`all`、物理卡索引、索引范围、设备 UUID 和 PCI BDF。容器设置了`ROCM_VERSION`，且未指定整卡或虚拟卡设备变量时，默认请求全部物理卡。选择方式与准入规则参见 3.1.2.1 和 3.1.2.6。

- 挂载所有 HCU

```bash
podman run -it -e HCU_VISIBLE_DEVICES=all <IMAGE>
```

- 挂载单个 HCU

```bash
podman run -it -e HCU_VISIBLE_DEVICES=0 <IMAGE>
```

- 挂载多个 HCU

```bash
podman run -it -e HCU_VISIBLE_DEVICES=0,1 <IMAGE>
```

#### 3.3.2.2 使用 CDI 方式挂载整卡

> [!TIP]  
> 需 Podman 3.2+版本支持

此方式需要生成 CDI spec 文件。

```bash
hcu-ctk cdi generate --output=/etc/cdi/hcu.yaml
```

可通过如下命令查看已生成的 CDI 设备。

```bash
hcu-ctk cdi list
```

通过`--device`指定 HCU 设备，其值可为节点所有 HCU（`hygon.com/hcu=all`）、单个 HCU（例如`hygon.com/hcu=0`或`hygon.com/hcu=hcu-T6T8290017030301`）

- 挂载所有 HCU

```bash
podman run -it --device hygon.com/hcu=all <IMAGE>
```

- 挂载单个 HCU

```bash
podman run -it --device hygon.com/hcu=0 <IMAGE>
```

- 挂载多个 HCU

```bash
podman run -it --device hygon.com/hcu=0 --device hygon.com/hcu=1 <IMAGE>
```

#### 3.3.2.3 使用环境变量挂载已切分虚拟卡

> [!TIP]  
> 虚拟卡创建、销毁等操作可参考[开发者社区文档](https://developer.sourcefind.cn/document/9169ef18-c10d-11f0-b077-0242ac150003?id=b782480c-e235-11f0-b9e4-0242ac150003)

通过 `-e` 设置 `VHCU_VISIBLE_DEVICES` 环境变量，变量值可为节点单个 vHCU（例如 `0`）、多个 vHCU（例如 `0,4`）。挂载条件和共享规则参见 3.1.2.4。

- 挂载单个 vHCU

```bash
podman run -it -e VHCU_VISIBLE_DEVICES=0 <IMAGE>
```

- 挂载多个 vHCU

```bash
# 不可同时挂载同一物理卡切分出来的 vHCU
podman run -it -e VHCU_VISIBLE_DEVICES=0,4 <IMAGE>
```

#### 3.3.2.4 使用环境变量动态切分并挂载虚拟卡

环境变量含义、取值及行为说明参见 3.1.2.5，将示例中的 docker 命令替换为 podman 即可。

```bash
podman run -it --rm -e HCU_VHCU_CORES=30 -e HCU_VHCU_MEM=8192 <IMAGE>
```

> [!TIP]  
> Podman 的回收钩子在容器删除时触发，建议使用`--rm`；若容器仅退出而未删除，虚拟卡会保留，可执行`hcu-ctk vhcu gc`兜底。

## 3.4 在 HCU-Device-Plugin 中感知 HCU 设备

HCU Device Plugin 可正常完成 Kubernetes 集群中 HCU/vHCU 设备资源分配，但其运行需要特权模式支持。借助 HCU Container Toolkit，可解决此限制，简化部署。

> [!TIP]  
> 关于 HCU Device Plugin 的详细介绍可查阅[开发者社区文档](https://developer.sourcefind.cn/document/87ee5c5b-c10d-11f0-b077-0242ac150003?id=8df80ff9-c10e-11f0-b077-0242ac150003)

### 3.4.1 配置写入

根据 Kubernetes 集群使用的容器运行时，执行对应命令调整其配置。

```bash
# 若集群所用容器运行时为 Docker，则只需重启 Docker 服务
systemctl daemon-reload
systemctl restart docker
# 若集群所用容器运行时为 Containerd，执行如下命令
hcu-ctk runtime configure --runtime=containerd --set-as-default
systemctl daemon-reload
systemctl restart containerd
```

### 3.4.2 工作模式

#### 3.4.2.1 标准模式

该模式的编排文件内容如下。

```yaml
apiVersion: apps/v1
kind: DaemonSet
metadata:
  name: hcu-device-plugin
  namespace: kube-system
spec:
  selector:
    matchLabels:
      name: hcu-dp-ds
  template:
    metadata:
      labels:
        name: hcu-dp-ds
    spec:
      tolerations:
      - key: CriticalAddonsOnly
        operator: Exists
      affinity:
        nodeAffinity:
          requiredDuringSchedulingIgnoredDuringExecution:
            nodeSelectorTerms:
            - matchExpressions:
              - key: hygon.com/hcu
                operator: In
                values:
                - "true"
              - key: hcu-mode
                operator: NotIn
                values:
                - mig
              - key: hcu
                operator: NotIn
                values:
                - "on"
      containers:
      - image: harbor.sourcefind.cn:5443/hcu/admin/base/hcu-device-plugin:v2.4.0
        name: hcu-dp-cntr
        env:
          - name: "HCU_VISIBLE_DEVICES"
            value: "all"
          - name: "PULSE"
            value: "30"
          - name: "RESOURCE_REGISTER_STRATEGY"
            value: "mixed"
          - name: "LOG_THRESHOLD"
            value: "INFO"
          - name: "LOG_VERBOSE"
            value: "2"
          - name: "LOG_OUTPUT"
            value: "true"
          - name: "POLICY"
            value: "0"
          - name: "NODE_NAME"
            valueFrom:
              fieldRef:
                fieldPath: spec.nodeName
        volumeMounts:
          - name: dp
            mountPath: /var/lib/kubelet/device-plugins
      volumes:
        - name: dp
          hostPath:
            path: /var/lib/kubelet/device-plugins
```

执行`kubectl apply -f k8s-hcu-plugin.yaml`完成部署并在 Pod 正常启动后，查看节点描述信息以确认生效。

```text
[root@worker1 ~]# kubectl describe no worker1 
Name:               worker1
Roles:              worker
Labels:             beta.kubernetes.io/arch=amd64
                    beta.kubernetes.io/os=linux
                    hygon.com/hcu=true
                    hygon.com/hcu.cu-count=120
                    hygon.com/hcu.name=K100_AI
                    hygon.com/hcu.vram=64G
                    kubernetes.io/arch=amd64
                    kubernetes.io/hostname=worker1
                    kubernetes.io/os=linux
                    node-role.kubernetes.io/worker=
...
Capacity:
  cpu:                32
  ephemeral-storage:  226604556Ki
  hugepages-1Gi:      0
  hugepages-2Mi:      0
  hygon.com/hcu:      3
  memory:             263750076Ki
  pods:               110
Allocatable:
  cpu:                31600m
  ephemeral-storage:  226604556Ki
  hugepages-1Gi:      0
  hugepages-2Mi:      0
  hygon.com/hcu:      3
  memory:             256051785732
  pods:               110
...
```

#### 3.4.2.2 MIG 模式

> [!TIP]  
> MIG 设备创建、销毁等操作可参考[开发者社区文档](https://developer.sourcefind.cn/document/9169ef18-c10d-11f0-b077-0242ac150003?id=4a82aeed-e242-11f0-b9e4-0242ac150003)

将使用 MIG 设备的节点添加上标签，并启用 MIG 模式，创建实例。

```bash
kubectl label no <MIG_NODE> hcu-mode=mig
```

该模式的编排文件内容如下。

```yaml
apiVersion: apps/v1
kind: DaemonSet
metadata:
  name: hcu-device-plugin-mig
  namespace: kube-system
spec:
  selector:
    matchLabels:
      name: hcu-dp-ds-mig
  template:
    metadata:
      annotations:
        scheduler.alpha.kubernetes.io/critical-pod: ""
      labels:
        name: hcu-dp-ds-mig
    spec:
      nodeSelector:
        hcu-mode: mig
        hygon.com/hcu: "true"
      tolerations:
        - key: CriticalAddonsOnly
          operator: Exists
      containers:
        - image: harbor.sourcefind.cn:5443/hcu/admin/base/hcu-device-plugin:v2.4.0
          name: hcu-dp-cntr
          env:
            - name: "HCU_VISIBLE_DEVICES"
              value: "all"
            - name: "PULSE"
              value: "30"
            - name: "RESOURCE_REGISTER_STRATEGY"
              value: "mig"
            - name: "LOG_THRESHOLD"
              value: "INFO"
            - name: "LOG_VERBOSE"
              value: "2"
            - name: "LOG_OUTPUT"
              value: "true"
            - name: "NODE_NAME"
              valueFrom:
                fieldRef:
                  fieldPath: spec.nodeName
          volumeMounts:
            - name: dp
              mountPath: /var/lib/kubelet/device-plugins
      volumes:
        - name: dp
          hostPath:
            path: /var/lib/kubelet/device-plugins
```

执行`kubectl apply -f k8s-hcu-plugin-mig.yaml`完成部署并在 Pod 正常启动后，查看节点描述信息以确认生效。

```text
[root@worker1 ~]# kubectl describe no worker1 
Name:               worker1
Roles:              worker
Labels:             beta.kubernetes.io/arch=amd64
                    beta.kubernetes.io/os=linux
                    hcu-mode=mig
                    hygon.com/hcu=true
                    hygon.com/hcu.cu-count=120
                    hygon.com/hcu.name=K100_AI
                    hygon.com/hcu.vram=64G
                    kubernetes.io/arch=amd64
                    kubernetes.io/hostname=worker1
                    kubernetes.io/os=linux
                    node-role.kubernetes.io/worker=
...
Capacity:
  cpu:                          32
  ephemeral-storage:            226604556Ki
  hugepages-1Gi:                0
  hugepages-2Mi:                0
  hygon.com/hcu-mig-2g-15gb:    1
  memory:                       263750076Ki
  pods:                         110
Allocatable:
  cpu:                          31600m
  ephemeral-storage:            226604556Ki
  hugepages-1Gi:                0
  hugepages-2Mi:                0
  hygon.com/hcu-mig-2g-15gb:    1
  memory:                       256051785732
  pods:                         110
...
```

#### 3.4.2.3 vHCU 动态切分模式

将启用动态切分模式的节点添加上标签。

```bash
kubectl label no <HAMI_NODE> hcu=on
```

该模式的编排文件内容如下。

```yaml
apiVersion: apps/v1
kind: DaemonSet
metadata:
  name: hcu-device-plugin-hami
  namespace: kube-system
spec:
  selector:
    matchLabels:
      name: hcu-dp-ds-hami
  template:
    metadata:
      labels:
        name: hcu-dp-ds-hami
    spec:
      tolerations:
      - key: CriticalAddonsOnly
        operator: Exists
      nodeSelector:
        hcu: "on"
      serviceAccountName: hcu-device-plugin
      containers:
      - image: harbor.sourcefind.cn:5443/hcu/admin/base/hcu-device-plugin:v2.4.0
        name: hcu-dp-cntr
        env:
          - name: "HCU_VISIBLE_DEVICES"
            value: "all"
          - name: "PULSE"
            value: "30"
          - name: "RESOURCE_REGISTER_STRATEGY"
            value: "hami"
          - name: "LOG_THRESHOLD"
            value: "INFO"
          - name: "LOG_OUTPUT"
            value: "true"
          - name: "LOG_VERBOSE"
            value: "2"
          - name: "POLICY"
            value: "0"
          - name: "RESOURCE_MULTIPLE"
            value: "false"
          - name: "NODE_NAME"
            valueFrom:
              fieldRef:
                fieldPath: spec.nodeName
        volumeMounts:
          - name: dp
            mountPath: /var/lib/kubelet/device-plugins
      volumes:
        - name: dp
          hostPath:
            path: /var/lib/kubelet/device-plugins

---
apiVersion: rbac.authorization.k8s.io/v1
kind: ClusterRole
metadata:
  name: hcu-device-plugin
rules:
  - apiGroups:
      - ""
    resources:
      - nodes
    verbs:
      - get
      - update
      - list
      - patch
  - apiGroups:
      - ""
    resources:
      - pods
    verbs:
      - update
      - patch
      - get
      - list
      - watch
---
apiVersion: rbac.authorization.k8s.io/v1
kind: ClusterRoleBinding
metadata:
  name: hcu-device-plugin
roleRef:
  apiGroup: rbac.authorization.k8s.io
  kind: ClusterRole
  name: hcu-device-plugin
subjects:
  - kind: ServiceAccount
    name: hcu-device-plugin
    namespace: kube-system
---
apiVersion: v1
kind: ServiceAccount
metadata:
  name: hcu-device-plugin
  namespace: kube-system
```

执行`kubectl apply -f k8s-hcu-plugin-hami.yaml`完成部署并在 Pod 正常启动后，查看节点描述信息以确认生效。  
另外，参考[开发者社区文档](https://developer.sourcefind.cn/document/9169ef18-c10d-11f0-b077-0242ac150003?id=b782480c-e235-11f0-b9e4-0242ac150003)完成 vHCU-Scheduler 安装部署。

```text
[root@worker1 ~]# kubectl describe no worker1 
Name:               worker1
Roles:              worker
Labels:             beta.kubernetes.io/arch=amd64
                    beta.kubernetes.io/os=linux
                    hcu=on
                    hygon.com/hcu=true
                    hygon.com/hcu.cu-count=120
                    hygon.com/hcu.name=K100_AI
                    hygon.com/hcu.vram=64G
                    kubernetes.io/arch=amd64
                    kubernetes.io/hostname=worker1
                    kubernetes.io/os=linux
                    node-role.kubernetes.io/worker=
Annotations:        ...
                    hami.io/node-hcu-register:
                      HCU-T6T8290019020401,4,65520,100,HCU-K100_AI,0,true,0,hami:HCU-T6T8290019030301,4,65520,100,HCU-K100_AI,1,true,1,hami:HCU-T6T8290017030301...
                    hami.io/node-handshake-hcu: Requesting_2026-01-28 11:25:27
                    hygon.com/node-hcu-register:
                      HCU-T6T8290019020401,4,65520,100,HCU-K100_AI,0,true,0,hami:HCU-T6T8290019030301,4,65520,100,HCU-K100_AI,1,true,1,hami:HCU-T6T8290017030301...
                    kubeadm.alpha.kubernetes.io/cri-socket: unix:///run/containerd/containerd.sock
                    node.alpha.kubernetes.io/ttl: 0
                    volumes.kubernetes.io/controller-managed-attach-detach: true
...
Capacity:
  cpu:                          32
  ephemeral-storage:            226604556Ki
  hugepages-1Gi:                0
  hugepages-2Mi:                0
  hygon.com/hcunum:             12
  memory:                       263750076Ki
  pods:                         110
Allocatable:
  cpu:                          31600m
  ephemeral-storage:            226604556Ki
  hugepages-1Gi:                0
  hugepages-2Mi:                0
  hygon.com/hcunum:             12
  memory:                       256051785732
  pods:                         110
...
```
