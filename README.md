# PostCC source code

PostCC is a social media publishing platform. This is the source code of the version running at [app.getpostcc.com](https://app.getpostcc.com), offered to its users under the [GNU AGPL-3.0](./LICENSE).

PostCC is a modified version of [OpenPost](https://github.com/getopenpost/openpost), © its authors and contributors. The PostCC name and logo are not licensed with the code. See [NOTICE.md](./NOTICE.md) for what changed and [MODIFIED-FILES.md](./MODIFIED-FILES.md) for the list of files. Upstream's own README is [README.upstream.md](./README.upstream.md).

## Run it with Docker

You need [Bun](https://bun.sh) (the version in `package.json`) and Docker with BuildKit. On Windows, run the commands in Git Bash.

```sh
bun install
bun run build -- frontend
docker build --file deploy/docker/Dockerfile \
  --build-context frontend_artifact=apps/server/cmd/openpost/public \
  --build-arg COMMIT=95ce2418ac56517321bbbcdec40f0c7911ef35f0 --tag postcc .

printf 'OPENPOST_JWT_SECRET=%s\nOPENPOST_ENCRYPTION_KEY=%s\n' "$(openssl rand -hex 32)" "$(openssl rand -hex 32)" > .env
docker run --env-file .env -p 8080:8080 -v postcc_data:/data postcc
```

Open <http://localhost:8080> and create the first account. Keep `.env`: the key in it decrypts stored account tokens. Settings are listed in [`.env.example`](./.env.example).

The image uses the database bundled with it. The name `OpenPost` remains in variable names, package names and parts of the documentation.

## Version

This copy is commit `95ce2418ac56` (2026-12-24) of PostCC. The "Source code" link in the running app points to the copy that matches it. History is not included.

## Support

This source is published so that users of PostCC have it. We do not promise support, fixes or answers to issues here. Questions about the hosted service, and reports of security problems: support@getpostcc.com. Please do not report a security problem in public.

---

# PostCC 源码

PostCC 是一个社交媒体发布平台。这里是 [app.getpostcc.com](https://app.getpostcc.com) 正在运行的版本的源码，按 [GNU AGPL-3.0](./LICENSE) 提供给它的用户。

PostCC 是 [OpenPost](https://github.com/getopenpost/openpost) 的修改版，上游版权归其作者和贡献者所有。PostCC 的名称和图标不随代码授权。改了什么见 [NOTICE.md](./NOTICE.md)，文件清单见 [MODIFIED-FILES.md](./MODIFIED-FILES.md)，上游原来的说明是 [README.upstream.md](./README.upstream.md)。

## 用 Docker 跑起来

需要 [Bun](https://bun.sh)（版本见 `package.json`）和带 BuildKit 的 Docker。命令和上面英文部分一样：装依赖、编网页、编镜像、生成两个密钥、启动。Windows 上请在 Git Bash 里跑。然后打开 <http://localhost:8080> 注册第一个账号。`.env` 要留好，里面的密钥用来解开保存的账号令牌。其他设置见 [`.env.example`](./.env.example)。

## 版本

这一份对应 PostCC 的提交 `95ce2418ac56`（2026-12-24）。运行中的应用里「源码」链接指向和它一致的那一份。不带提交历史。

## 支持

公开源码是为了让 PostCC 的用户拿到它。我们不承诺在这里提供支持、修复或回复问题。关于托管服务的问题和安全漏洞，请写信到 support@getpostcc.com；安全漏洞请不要公开发布。
