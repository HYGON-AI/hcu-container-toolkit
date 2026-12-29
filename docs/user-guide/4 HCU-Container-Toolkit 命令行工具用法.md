# 4 HCU-Container-Toolkit 命令行工具用法

hcu-ctk 是进行运行时配置及管理 HCU 容器的命令行工具，可根据需求执行对应子命令。其各子命令使用可移步相应的文档。

## 4.1 运行时配置调整

hcu-ctk runtime configure 子命令提供了多项参数，以方便对指定运行时配置调整。可用参数如下：

- `--runtime`：目标容器运行时，可指定`docker`、`containerd`、`podman`，默认值为`docker`
- `--config`：容器运行时配置文件路径，仅在用户自行调整过配置文件路径的情况下指定
- `--hcu-runtime-name`：写入目标容器运行时配置的 HCU Runtime 命令，默认值为`hcu`
- `--hcu-runtime-path`或`--runtime-path`：HCU Container Runtime 二进制路径，默认值为`hcu-container-runtime`
- `--hcu-set-as-default`或`--set-as-default`：指定 HCU Runtime 为目标容器运行时配置中的默认运行时，默认值为`false`
- `--cdi.enabled`或`--cdi.enable`：在目标容器运行时配置中启用 CDI，默认值为`false`
- `--remove`：在目标容器运行时配置中移除 HCU Runtime
- `--rollback`：回滚目标容器运行时配置
- `--dry-run`：将调整输出到控制台，不写入到目标容器运行时配置文件中

示例用法如下：

```bash
# 在Docker运行时配置中加入HCU Runtime，并将其设置为默认运行时，且启用CDI
$ hcu-ctk runtime configure --runtime=docker --set-as-default --cdi.enabled
$ cat /etc/docker/daemon.json
{
    "debug": false,
    "default-runtime": "hcu",
    "features": {
        "cdi": true
    },
    "runtimes": {
        "hcu": {
            "args": [],
            "path": "hcu-container-runtime"
        }
    }
}

# 通过 dry-run 在控制台中查看待写入的配置
$ hcu-ctk runtime configure --runtime=docker --set-as-default --cdi.enabled --dry-run
WARN[0000] Ignoring runtime-config-override flag for docker 
INFO[0000] Loading config from /etc/docker/daemon.json  
{
    "debug": false,
    "default-runtime": "hcu",
    "features": {
        "cdi": true
    },
    "runtimes": {
        "hcu": {
            "args": [],
            "path": "hcu-container-runtime"
        }
    }
}

# 移除 Docker 配置文件中 HCU Runtime 部分
$ hcu-ctk runtime configure --runtime=docker --remove
WARN[0000] Ignoring runtime-config-override flag for docker 
INFO[0000] Loading config from /etc/docker/daemon.json  
INFO[0000] Wrote updated config to /etc/docker/daemon.json 
INFO[0000] It is recommended that docker daemon be restarted. 
$ cat /etc/docker/daemon.json
{
    "debug": false,
    "default-runtime": "runc",
    "features": {
        "cdi": true
    }
}

# 回滚 Docker 配置文件
$ hcu-ctk runtime configure --runtime=docker --rollback
WARN[0000] Ignoring runtime-config-override flag for docker 
INFO[0000] Restored the backup file /etc/docker/daemon.json.hcu-ctk.bak 
$ cat /etc/docker/daemon.json 
{
  "debug": false
}
```

## 4.2 CDI 管理

hcu-ctk cdi 子命令可以实现 CDI 规范生成、校验、展示等功能，以便在容器中访问和使用 CDI 设备。

> [!TIP]  
> CDI 介绍可参考[此地址](https://github.com/cncf-tags/container-device-interface)

### 4.2.1 cdi list

hcu-ctk cdi list 子命令可通过已生成的 CDI 规范展示相应 CDI 设备。该子命令提供了`--spec-dir`参数指定 CDI 规范文件所在目录，参数默认值为`“/etc/cdi,/var/run/cdi”`。

示例用法如下：

```bash
# 从默认目录读取 CDI 规范文件
$ hcu-ctk cdi list
INFO[0000] Found 1 CDI devices                          
hygon.com/hcu=0
hygon.com/hcu=all
hygon.com/hcu=hcu-TPXS300002100601

# 指定文件目录读取
$ hcu-ctk cdi list --spec-dir /tmp
INFO[0000] Found 1 CDI devices                          
hygon.com/hcu=0
hygon.com/hcu=all
hygon.com/hcu=hcu-TPXS300002100601
```

### 4.2.2 cdi generate

hcu-ctk cdi generate 子命令负责生成 CDI 规范文件，其可用参数如下：

- `--output`：CDI 规范写入文件路径，若设置空值或忽略则将 CDI 规范输出到控制台
- `--format`：CDI 规范的格式，可配置为`json`或`yaml`，默认值为`yaml`
- `--device-name-strategy`：指定设备名称的生成策略，可选`index`、`uuid`、`type-index`，默认值为`index,uuid`
- `--hcu-cdi-hook-path`或`--hcu-ctk-path`：指定 hcu-cdi-hook 二进制的路径，一般情况下无需指定
- `--vendor`或`--cdi-vendor`：自定义设备商 ID，默认值为`hygon.com`
- `--class`或`--cdi-class`：自定义设备类型，默认值为`hcu`

示例用法如下：

```bash
# 生成 CDI 规范，并写入到 /etc/cdi/hcu.yaml 中
$ hcu-ctk cdi generate --output /etc/cdi/hcu.yaml
$ hcu-ctk cdi list
INFO[0000] Found 1 CDI devices                          
hygon.com/hcu=0
hygon.com/hcu=all
hygon.com/hcu=hcu-TPXS300002100601

# 指定设备名称生成策略为 type-index 和 index
$ hcu-ctk cdi generate --device-name-strategy "type-index,index" --output /etc/cdi/hcu.yaml
$ hcu-ctk cdi list
INFO[0000] Found 1 CDI devices                          
hygon.com/hcu=0
hygon.com/hcu=all
hygon.com/hcu=hcu0
```

### 4.2.3 cdi validate

hcu-ctk cdi validate 子命令可对已生成的 CDI 规范文件进行校验，该功能适用于 HCU 硬件环境有变动的场景。该子命令提供了`--path`参数指定 CDI 规范文件路径，参数默认值为`/etc/cdi/hcu.yaml`。

示例用法如下：

```bash
# 校验默认路径的 CDI 规范文件
$ hcu-ctk cdi validate
...
CDI spec is valid

# 指定 CDI 规范文件路径
$ hcu-ctk cdi validate --path /tmp/hcu.yaml
...
CDI spec is valid
```

### 4.2.4 cdi transform

hcu-ctk cdi transform root 子命令可对 CDI 规范中挂载目录进行转换，该功能适用于驱动目录等有调整的场景。其可用参数如下：

- `--from`：指定待转换目录
- `--to`：指定转换后的目录
- `--relative-to`：指定转换的目录为本地目录或容器内目录，可选`host`和`container`，默认值为`host`
- `--input`：指定待转换文件，也可指定为`-`，代表在控制台输入 CDI 规范。默认值为`-`
- `--output`：指定转换后写入的文件，若未指定或指定为空，则将 CDI 规范输出到控制台

示例用法如下：

```bash
# 将 /etc/cdi/hcu.yaml 中挂载信息的本地目录 /opt/hyhal 调整为 /usr/local/hyhal，输出到控制台
hcu-ctk cdi transform root --from /opt/hyhal --to /usr/local/hyhal --relative-to host --input /etc/cdi/hcu.yaml

# 将 /etc/cdi/hcu.yaml 中挂载信息的本地目录 /opt/hyhal 调整为 /usr/local/hyhal，并写回到原文件
hcu-ctk cdi transform root --from /opt/hyhal --to /usr/local/hyhal --relative-to host --input /etc/cdi/hcu.yaml --output /etc/cdi/hcu.yaml
```

## 4.3 HCU-Container-Toolkit 配置管理

hcu-ctk config 子命令可对 HCU Container Toolkit 配置进行展示、生成、调整等操作，其可用参数如下：

- `--set`：设定待调整的配置项，若仅设定配置项的键，则其等同于`key=true`；若配置项的值为列表且有多个元素，则各元素之间使用`:`分隔
- `--config-file`或`--config`或`-c`：指定配置来源，默认值为`/etc/hcu-container-runtime/config.toml`
- `--in-place`或`-i`：指定是否将调整的配置项写回到来源文件，默认值为`false`；该参数和`--output`不可同时使用
- `--output`或`-o`：指定调整后配置写入的文件；若该参数未指定且同时未指定`--in-place`，调整后配置输出到控制台；该参数和`--in-place`不可同时使用

示例用法如下：

```bash
# 展示默认配置文件中的配置
hcu-ctk config

# 调整配置项，并将结果输出到控制台查看 
hcu-ctk config --set hcu-container-runtime.runtimes=runc:crun --set hcu-container-runtime.log-level=debug

# 调整配置项，并将结果写回到默认配置文件
hcu-ctk config --set hcu-container-runtime.debug="/var/log/hcu-container-runtime.log" -i

# 从指定文件获取配置并进行调整，并将结果写入到 /tmp/config.toml 中
hcu-ctk config -c /etc/hcu-container-runtime/config.toml --set hcu-container-runtime.log-level=info -o /tmp/config.toml
```

另外，hcu-ctk config default 子命令可展示、生成默认的 HCU Container Toolkit 配置。该子命令提供了`--output`（或`-o`）来指定默认配置的写入文件路径，若未指定，则将默认配置输出到控制台。

示例用法如下：

```bash
# 展示默认配置
hcu-ctk config default

# 将默认配置写入到指定文件中
hcu-ctk config default -o /etc/hcu-container-runtime/config.toml 
```

## 4.4 HCU 可访问性配置

HCU Tracker 用于配置整卡共享或独占策略，并查看整卡预约、虚拟卡及其访问预约。默认处于 disabled 状态，启用后才执行整卡独占限制。

> [!TIP]  
> 适用于 legacy 模式下通过`HCU_VISIBLE_DEVICES`、`NVIDIA_VISIBLE_DEVICES`、`--gpus`和`swarm-resource`指定的环境变量（默认`DOCKER_RESOURCE_HCU`）请求的整卡，包括镜像默认请求全部卡的情况。整卡与虚拟卡互斥检查不受 Tracker 开关影响；CDI 方式不受此准入机制约束。

### 4.4.1 启用/禁用 HCU Tracker

可通过 hcu-ctk 对 HCU Tracker 的启用或禁用进行调整。

```bash
# 功能启用
hcu-ctk hcu-tracker enable
# 功能禁用
hcu-ctk hcu-tracker disable
```

禁用后不再执行`exclusive`限制，但保留策略和访问预约，仍会阻止整卡与同卡 vHCU 混用。启用、禁用和以下管理命令均应以 root 身份执行。

### 4.4.2 查看 HCU Tracker Status

无论 HCU Tracker 是否启用，均可通过 status 查看按 PCI BDF 汇总的准入状态。示例中卡 0 空闲，卡 1 存在管理员预切分且尚未挂载的 vHCU：

```bash
$ hcu-ctk hcu-tracker status
Admission inventory (advisory snapshot); whole-card policy enabled=true
pci=0000:07:00.0 driver=0 present=true detached=false policy=exclusive new-whole-card=eligible subject to admission recheck
pci=0000:0a:00.0 driver=1 present=true detached=false policy=shared new-whole-card=denied: driver vHCU instances exist
  vdev=0 source=external tenants=0
```

主要字段含义如下：

| 字段 | 含义 |
| --- | --- |
| `whole-card policy enabled` | 是否启用整卡独占策略 |
| `pci` / `driver` | 物理卡 PCI BDF / `hy-smi`物理卡编号；编号无法确认时为`-1` |
| `present` / `detached` | 是否检测到物理卡 / Tracker 是否保留该缺失卡的预约 |
| `policy` | 已配置的整卡策略，`shared`或`exclusive`；Tracker 禁用时不执行独占限制 |
| `new-whole-card` | 新整卡请求是否满足当前快照条件；`denied`后列出拒绝原因 |
| `whole owner` / `tracker-only owner` / `legacy whole owner` | 整卡访问预约 / 仅 Tracker 中存在的预约 / 旧版无 token 预约 |
| `dynamic owner` | 动态分配归属容器，以及阶段、分配标识和最近错误 |
| `vdev` / `tenants` | 虚拟卡编号 / 该虚拟卡的访问预约数 |
| `source` | `external`为未匹配动态归属记录的驱动实例；`dynamic-record`为匹配配置身份的动态实例；`unverified-dynamic-record`为归属身份未确认；`absent-or-unknown`为只有访问预约、未确认驱动实例 |
| `access owner` | 虚拟卡访问容器；访问预约不授予销毁虚拟卡的权限 |
| `status` / `reason` | 单条虚拟卡访问预约的检查结果及原因，见下文 |
| `scope` / `token` | 预约所属 OCI 运行时查询命令及预约标识，用于区分运行时范围和预约实例 |

`eligible subject to admission recheck`仅表示当前快照未发现阻止整卡申请的条件，创建容器时仍会重新检查。`UNKNOWN`表示某项状态读取失败，命令以非零状态退出；应先处理对应错误，不能将其视为空闲。

虚拟卡访问预约中，`authorized`表示与 active 动态归属记录匹配，`shared`表示管理员预切分实例共享，`unauthorized-tenant`表示容器 ID 或 OCI 运行时范围与动态归属者不同；`blocked`表示动态记录不为 active，`unverified`表示实例、身份或归属无法确认。这些标记仅用于排查，不会自动中断已有容器或撤销预约。升级前遗留的越权访问，应先停止并删除对应访问容器，再清理残留预约。

status 不会初始化或重置 Tracker 记录。`hcu-ctk vhcu status`也输出此准入视图，并在其后补充容量和虚拟卡数量。

### 4.4.3 调整容器对 HCU 的访问权限

HCU Tracker 中 HCU 的可访问性有两种：

- `shared` 表示允许多个整卡容器同时访问。默认情况下，所有 HCU 均为 shared。
- `exclusive` 表示启用 HCU Tracker 后，一张物理卡同时最多保留一个整卡访问预约。

上述策略只限制整卡预约，不限制一张卡可以切分出的 vHCU 数量。管理员预切分的实例允许共享；动态实例仅允许归属容器在同一 OCI 运行时范围内访问，且记录为`active`、父卡及配置身份一致，参见文档 3 的 3.1.2.4。

无论策略为何，只要父卡存在 vHCU、虚拟访问预约或保留的动态归属记录，就不能新申请整卡；反之，整卡预约也会阻止该卡动态切分和静态 vHCU 挂载。

选择项支持 HCU 枚举编号、编号范围、设备 UUID、完整 PCI BDF 和`all`，多个选择项以逗号分隔。同一物理卡的 XCP 分区会一并调整，策略按父卡 PCI BDF 保存。该命令的编号与`HCU_VISIBLE_DEVICES`物理卡索引、`HCU_VHCU_DEVICE`编号不保证一致，参见文档 3 的 3.1.2.6。

可先通过`status`确认目标卡的`pci`字段，再按 PCI BDF 调整权限。策略需要启用 HCU Tracker 才生效。

```bash
# 调整多个 HCU 为 exclusive 权限
# 若 HCU 此时已被多个容器使用，则配置失败
hcu-ctk hcu-tracker 0-3 exclusive

# 按 PCI BDF 调整整张物理卡（包括该卡所有 XCP 分区）
hcu-ctk hcu-tracker 0000:07:00.0 exclusive

# 调整单个 HCU 为 exclusive 权限
hcu-ctk hcu-tracker 4 exclusive

# 调整所有 HCU 为 shared 权限
hcu-ctk hcu-tracker all shared

# 查看策略和当前预约
hcu-ctk hcu-tracker status
```

### 4.4.4 重置 HCU Tracker

卡的枚举编号变化时，Tracker 按 PCI BDF 保留策略与预约，缺失卡的预约保留为 detached，无需在每次虚拟化操作后重置。

确需重建 Tracker 状态时，先删除相关容器并清理残留访问预约，再执行 reset。存在活动或 detached 预约时，reset 会失败，不能用它强制清除占用。

```bash
hcu-ctk hcu-tracker reset
```

### 4.4.5 回收残留访问预约

正常删除容器时，回收钩子自动释放本次整卡或虚拟卡访问预约；钩子异常时，可执行以下命令：

```bash
hcu-ctk hcu-tracker gc
hcu-ctk hcu-tracker status
```

gc 仅在预约超过 2 分钟保护期、创建进程已退出，且记录的 OCI 运行时连续两次确认容器不存在时释放预约。容器仍存在（包括已停止但未删除）、查询失败或无法确认创建进程时，保留预约并输出`Preserved`及原因。

该命令只清理访问预约，不销毁 vHCU。若仍有动态分配记录，可继续按 4.7.5 执行`hcu-ctk vhcu gc`；不要通过删除状态文件或`/etc/vdev`配置来清理占用。

## 4.5 Docker 容器中文件读写权限调整

在 Docker 默认的 rootful 模式下，Linux 普通用户启动的容器在使用`-v`挂载目录时可以赋予目录写入权限，即使该目录是其他 Linux 用户目录也可在容器内对目录下文件进行删增修改等操作。为规避这一问题带来的安全风险，可执行`hcu-ctk rootless`命令进行限制。

> [!TIP]  
> 该子命令仅用于 Docker 容器运行时

示例用法如下：

```bash
# 设置 rootless 权限
root@worker1$ hcu-ctk rootless

# test 用户运行容器，并挂载 test1 用户目录 
test@worker1$ docker run -ti --rm -e HCU_VISIBLE_DEVICES=0 -v /home/test1:/home/test1:rw <IMAGE> bash
# 无法在容器内的 test1 目录中创建新文件
root@5a3b63e3f91b:/workspace# touch /home/test1/aa
touch: cannot touch '/home/test1/aa': Read-only file system
```

## 4.6 查看占用 HCU 的容器

hcu-ctk container 子命令可查看占用 HCU 的容器，其可用参数如下：

- `--hcus`或`-d`：指定 HCU Index，默认值为`all`
- `--runtime`或`-r`：指定容器运行时，可选`docker`、`containerd`、`podman`，默认值为`docker`
- `--namespace`或`-n`：指定 Containerd 容器所在命名空间，默认值为`default`

> [!TIP]  
> 该功能需占用 HCU 的容器内有相应进程启动，若只是被挂载到容器而未被使用，则不会将对应容器返回  
> 若指定容器运行时为`containerd`，则需环境已安装 nerdctl 工具

示例用法如下：

```bash
# 查看占用 HCU 0 的 Docker 容器信息
$ hcu-ctk container -d 0
+--------+-------------------+------------------+
| HCU ID | Unique ID         | Container Names  |
+--------+-------------------+------------------+
| 0      | 0x7100F95CEE8450C1| magical_archimedes|
+--------+-------------------+------------------+
# 查看占用 HCU 且运行在 K8s.io 命名空间内的 Containerd 容器
$ hcu-ctk container -r containerd -n k8s.io
+--------+-------------------+----------------+
| HCU ID | Unique ID         | Container Names|
+--------+-------------------+----------------+
| 0      | 0x73873C7BC4E61081| custom-cc023   |
+--------+-------------------+----------------+
```

## 4.7 动态 vHCU 切分管理

hcu-ctk vhcu 子命令用于动态 vHCU 切分功能的环境自检与运维管理。

### 4.7.1 vhcu check

对宿主机执行自检，确认是否满足动态切分的前置条件，包括运行时模式（`legacy`或`auto`）、配置开关、root 权限、DTK 驱动版本（≥ 6.2.26）、`hy-smi virtual` 可用性及各卡容量探测。

```bash
$ hcu-ctk vhcu check
Dynamic vHCU split enabled in config : true
hy-smi path                         : /opt/hyhal/bin/hy-smi
hy-smi resolved from                : well-known
Running as root                     : true
hy-smi virtual usable               : true
Driver version                      : 6.3.31-V1.5.1 (minimum 6.2.26)
Per-card vdev limit (config)        : 4
State dir                           : /run/hcu-container-toolkit/vhcu
Capacity probe                     : OK (1 card(s), driver-reported remaining)
Result: OK
```

其中`hy-smi resolved from`表示 hy-smi 的解析来源：`config` 为配置项`hysmi-path`指定，`well-known`为 DTK 常见安装目录，`PATH`为环境变量查找。显示`PATH`时会输出告警，因为容器运行时由 containerd/docker 派生、PATH 与当前 shell 不同，可能解析到另一份 hy-smi；此时建议通过配置项`hysmi-path`固定路径。

### 4.7.2 vhcu status

先展示与`hcu-tracker status`相同的准入视图（字段见 4.4.2），再展示每张物理卡的总容量、剩余容量、虚拟卡槽位占用，以及 Toolkit 当前管理的虚拟卡数量。以下为空闲卡示例：

```bash
$ hcu-ctk vhcu status
Admission inventory (advisory snapshot); whole-card policy enabled=false
pci=0000:81:00.0 driver=0 present=true detached=false policy=shared new-whole-card=eligible subject to admission recheck
------------------------------------------------------------------------------------------------------------------------------------------
DEVICE  PCI BUS ID           TOTAL CU    TOTAL (MiB)  REMAIN CU     REMAIN (MiB)  SLOTS      SOURCE
------------------------------------------------------------------------------------------------------------------------------------------
0       0000:81:00.0         120         65520        120           65520         0/4        driver
------------------------------------------------------------------------------------------------------------------------------------------
Toolkit-managed dynamic vHCUs: 0
```

其中 SOURCE 列为`driver`时，剩余容量直接来自驱动；为`derived`时表示驱动未提供剩余量，由 Toolkit 依据总容量与已用量推算得出。`SLOTS`包含管理员预切分的实例；显示`(excluded)`时，下一行给出该卡不能参与动态分配的原因。

`Toolkit-managed dynamic vHCUs`只统计已有虚拟卡编号的动态记录，不包含预切分实例和未确认编号的记录。完整阶段与异常信息应结合`vhcu list/show`查看。

### 4.7.3 vhcu list

列出当前所有动态切分的归属记录，包括归属容器、阶段（creating、active、pending、releasing）、所在物理卡、虚拟卡编号及资源配置。`CORES`为请求的算力百分比，`MEM (MiB)`为请求显存，`VDEV`为`-`表示尚未确认虚拟卡编号。

```bash
$ hcu-ctk vhcu list
----------------------------------------------------------------------------------------------------------------------------------
CONTAINER          PHASE       DEVICE    VDEV      PCI BUS ID           CORES      MEM (MiB)
----------------------------------------------------------------------------------------------------------------------------------
a4e19862b4e2       active      0         0         0000:81:00.0         30         8192
----------------------------------------------------------------------------------------------------------------------------------
```

### 4.7.4 vhcu show

查看指定容器的虚拟卡归属详情，输出为 JSON，包含`phase`、物理卡/虚拟卡编号、资源配置及`lastError`等字段。参数必须为完整容器 ID，不支持容器名称或短 ID。

```bash
$ hcu-ctk vhcu show a4e19862b4e2a1b04a1f793f346d0411f4a0a3857578c526a25ac6c858168fd8
```

Docker 可先通过`docker inspect --format '{{.Id}}' <CONTAINER>`获取完整 ID。`creating`表示分配尚未完成，`pending`表示分配结果或归属无法确认，需要人工核查；`releasing`表示回收尚未完成。

### 4.7.5 vhcu gc

兜底回收已停止或不存在容器的动态虚拟卡。正常回收由运行时删除实例时触发的钩子完成，Docker、Containerd 和 Podman 的差异见文档 3 的 3.1.2.5。当前未内置周期回收任务，有需要时可自行通过 systemd timer 定期执行。

```bash
$ hcu-ctk vhcu gc
No dynamic vHCU to reclaim
```

回收钩子的执行结果记录在`/var/log/hcu-container-toolkit-vhcu.log`。若虚拟卡未回收，先查看该日志，再通过`vhcu show <完整容器 ID>`查看阶段与错误；没有日志时，检查运行时日志和钩子是否执行。

回收前，gc 会再次查询原 OCI 运行时，确认容器已停止或不存在。`releasing`阶段的记录同样需要确认。销毁成功后，gc 会清理归属容器对该实例的访问预约，保留其他设备的预约。若回收中断，请先执行`hcu-ctk vhcu gc`完成回收，再用相同容器 ID 申请新的动态虚拟卡。

若 vHCU 仍有其他容器的访问预约（例如升级前遗留的访问），回收会失败并保留资源。先删除这些访问容器，必要时按 4.4.5 清理残留访问预约，再重试`vhcu gc`。状态无法确认、配置身份不匹配或存在`pending`记录时，不会强制销毁；命令会输出保留项并以非零状态退出。保留记录的处理步骤见 4.7.6。

> [!WARNING]  
> gc 仅回收 Toolkit 有归属记录的虚拟卡。驱动中存在但无归属记录的虚拟卡（可能为管理员预切分的实例）只会输出告警，不会被销毁。

### 4.7.6 vhcu resolve

用于处理 gc 保留的异常归属记录。以 root 身份操作，先停止并删除归属容器及相关访问容器，再核查记录和资源状态：

```bash
hcu-ctk vhcu show <CONTAINER_ID>
hcu-ctk hcu-tracker status
hcu-ctk hcu-tracker gc
```

resolve 要求原 OCI 运行时确认归属容器已不存在、创建进程已退出，且相关访问预约已释放。容器仅停止但未删除、运行时或驱动查询失败、创建进程身份无法确认时，保留记录。

- 实例已不存在：使用`--forget`清理归属记录。虚拟卡编号未确认时，要求父卡上已无 vHCU；父卡身份也未知时，要求全部卡上已无 vHCU。已记录的父卡无法检测到时，不能视为实例已不存在。
- 原实例仍存在且身份可核对：使用`--vdev N`将记录转为`releasing`，再通过`vhcu gc`回收。必须匹配原父卡、主机启动标识、配置身份和资源，且不存在冲突归属。不能仅凭编号认领实例；原身份缺失、编号被复用或配置已替换时，此方式会被拒绝，需先按驱动管理流程核查和处理相关实例，再重新判断能否`--forget`。

两种操作默认只预览，输出 JSON 中的`applied`为`false`。确认操作目标后，将`confirmation`值填入`--confirm`，使用相同操作再次执行。记录变化或操作不同会使确认标识失效；执行时仍会重新检查实时状态。所有选项应放在容器 ID 前。

```bash
# 预览清理已无实例的归属记录
hcu-ctk vhcu resolve --forget <CONTAINER_ID>
# 使用上一步输出的 confirmation 确认执行
hcu-ctk vhcu resolve --forget --confirm <CONFIRMATION> <CONTAINER_ID>

# 或：预览恢复原实例的回收流程
hcu-ctk vhcu resolve --vdev 7 <CONTAINER_ID>
hcu-ctk vhcu resolve --vdev 7 --confirm <CONFIRMATION> <CONTAINER_ID>
hcu-ctk vhcu gc
```

resolve 本身不创建或销毁 vHCU，也不修改或删除`/etc/vdev`配置；`--forget`只删除归属记录，`--vdev`保留原分配标识供后续安全回收。不要通过直接修改状态文件绕过检查。
