// Facts every page of the developer documentation shares.
export const SITE = {
  name: "PostCC",
  origin: "https://docs.getpostcc.com",
  home: "https://getpostcc.com",
  app: "https://app.getpostcc.com",
  api: "https://app.getpostcc.com/api/v1",
  mcp: "https://app.getpostcc.com/mcp",
  email: "support@getpostcc.com",
};

// English is the root; every other language lives under its prefix.
export const LOCALES = [
  { code: "en", htmlLang: "en", prefix: "", label: "English" },
  { code: "zh", htmlLang: "zh-Hans", prefix: "/zh", label: "中文" },
];

// The pages, in the order the sidebar lists them. A page's Markdown is
// content/<language>/<file>.md in every language.
export const PAGES = [
  { file: "index", path: "/" },
  { file: "quickstart", path: "/quickstart/" },
  { file: "tokens", path: "/tokens/" },
  { file: "posts", path: "/posts/" },
  { file: "media", path: "/media/" },
  { file: "webhooks", path: "/webhooks/" },
  { file: "mcp", path: "/mcp/" },
  { file: "reference", path: "/reference/" },
];

export const STRINGS = {
  en: {
    siteTitle: "Developers",
    skip: "Skip to content",
    menu: "Menu",
    pages: "Documentation",
    onThisPage: "On this page",
    language: "Language",
    copy: "Copy",
    copied: "Copied",
    openApp: "Open PostCC",
    website: "Website",
    help: "Help center",
    privacy: "Privacy",
    terms: "Terms",
    previous: "Previous",
    next: "Next",
    notFoundTitle: "Page not found",
    notFoundBody: "This page does not exist. Start from the overview.",
    notFoundLink: "Developer documentation",
    reference: {
      read: "Read",
      write: "Change",
      method: "Request",
      does: "What it does",
      access: "Token needs",
      readAccess: "REST API read-only",
      writeAccess: "REST API read and change",
      key: "Send an Idempotency-Key",
    },
  },
  zh: {
    siteTitle: "开发者",
    skip: "跳到正文",
    menu: "菜单",
    pages: "文档",
    onThisPage: "本页内容",
    language: "语言",
    copy: "复制",
    copied: "已复制",
    openApp: "打开 PostCC",
    website: "官网",
    help: "帮助中心",
    privacy: "隐私政策",
    terms: "服务条款",
    previous: "上一篇",
    next: "下一篇",
    notFoundTitle: "没有找到这个页面",
    notFoundBody: "这个页面不存在。可以从概览开始看。",
    notFoundLink: "开发者文档",
    reference: {
      read: "读取",
      write: "修改",
      method: "请求",
      does: "作用",
      access: "令牌需要",
      readAccess: "REST API 只读",
      writeAccess: "REST API 读写",
      key: "需要带 Idempotency-Key",
    },
  },
};
