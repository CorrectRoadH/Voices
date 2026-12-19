# 开发与测试

需要 Python 3、Go 1.27.4、Air、Node.js 26.15.1、Vite+ 1.7.0（`vp`，使用 pnpm）、Docker、FFmpeg/ffprobe。命令均在仓库根目录执行，命令说明见 [命令](cli.md)。

## 本地运行

参考 `.env.example` 在根目录创建 `.env`，至少设置：

```sh
DATABASE_URL=postgres://voices:password@127.0.0.1:54329/voices?sslmode=disable
POSTGRES_PASSWORD=password
LISTEN_ADDR=0.0.0.0:18080
PUBLIC_BASE_URL=http://<本机局域网 IP>:5173
# 可选：SONIOX_API_KEY / ASSEMBLYAI_API_KEY
```

```sh
vp -C web install --frozen-lockfile
vp -C update-worker install --frozen-lockfile
vp run db:up        # 开发 PostgreSQL，仅绑定 127.0.0.1:54329
air .             # 终端一：后端热重启
vp run dev          # 终端二：前端 5173，API 代理到 18080
```

访问 `PUBLIC_BASE_URL` 指定的地址；登录来源须与它一致，更换 IP 或主机名时同步修改并重启。`vp run db:down` 停止数据库并保留数据卷。前端只暴露 `VITE_` 前缀的环境变量。业务配置的数据库优先规则见 [运维](operations.md#配置)。

### 将本地开发数据库从 PostgreSQL 18 升到 19

默认 Compose 项目名 `voices-dev` 下，新卷为 `voices-dev_postgres_data_pg19`，旧卷为 `voices-dev_postgres_data`。如果自定义了项目名，使用对应的卷名前缀。全新环境可直接执行 `vp run db:up`。

1. 停止写入开发库的应用进程。仍使用旧版 `compose.dev.yaml` 时，导出 `voices` 库并停止旧数据库。

   ```sh
   umask 077
   docker compose -f compose.dev.yaml exec -T db pg_dump -U voices -d voices -Fc > voices-pg18.dump &&
     vp run db:down
   ```

2. 切换到新版 `compose.dev.yaml`，启动使用新卷的数据库。在启动应用前，将备份导入空的 `voices` 库。

   ```sh
   vp run db:up &&
     docker compose -f compose.dev.yaml exec -T db pg_restore -U voices -d voices --single-transaction < voices-pg18.dump
   ```

3. 启动应用并核对原有数据。需要回退时，停止写入并执行 `vp run db:down`，再用旧版 `compose.dev.yaml` 执行 `vp run db:up`。旧卷只包含切换前的数据。

## 测试

```sh
# 独立测试数据库；每个测试使用随机 schema 并清理。
TEST_DATABASE_URL='postgres://user:password@localhost:5432/voices_test?sslmode=disable' vp run check
# 大文件验收：约 1 GiB 与接近 2 GiB 的 WAV。
VOICES_LARGE_TEST=1 TEST_DATABASE_URL=... ./scripts/go.sh test ./internal/app -run TestLargeHTTPUploadsBoundedMemory -v
# e2e：自动构建前端，启动真实 Go/隔离 PostgreSQL fixture。
vp -C web exec e2e-web install chromium
TEST_DATABASE_URL=... vp run test:e2e
# NixOS 等环境可设置 E2E_CHROMIUM_EXECUTABLE_PATH 指定系统 Chromium。
concord check --json
concord doctor --json
```

未设置 `TEST_DATABASE_URL` 时 Go 集成测试会跳过，这不算数据库验收通过。服务商测试只替换外部 HTTP 边界，不调用真实付费 API。

浏览器用例统一位于 `web/tests/*.e2e.ts`，用中文描述操作与验收，使用 tester-army/e2e。测试代理模型配置与调用边界遵守[交付机制](engineering/delivery/README.md#测试分工)。失败报告与截图位于 `web/.e2e/<流程>/`。测试分工见 [交付机制](engineering/delivery/README.md#测试分工)。

本地 `vp run test:voiceprints:air` 用隔离数据库启动真实 Air，验证内置模型建档与自动关联，不调用外部模型服务。

声纹功能定向验收：隔离 `TEST_DATABASE_URL` 下执行 `vp run test:voiceprints` 和 `vp run test:voiceprints:browser`；后者使用真实 Go/PostgreSQL/Chromium，仅替代外部 STT 和声纹推理边界，不调用测试代理模型。上述 Go 测试也实际运行内置 CPU 模型；分发方式见[内置推理](feature/people/architecture/embedded-voiceprints.md)。本地 Go 命令通过 `scripts/go.sh` 启用 CGO，需 C/C++ 编译器；NixOS 缺少编译器时自动使用 nix shell gcc。Air 已使用此入口，无需模型服务或 URL。
