import * as React from "react";
import {
  Badge,
  Button,
  SettingsCard,
  SettingsRow,
  SettingsRowLabel,
  Spinner,
  toast,
} from "@vantaloom/ui";
import {
  SETTINGS_DIALOG_IDS,
  settingsPagesList,
} from "@vantaloom/plugin-sdk";

function renderRowLabel(title, subtitle) {
  return React.createElement(
    SettingsRowLabel,
    null,
    React.createElement(
      "div",
      { className: "flex flex-col gap-0.5" },
      React.createElement("span", { className: "text-label font-medium text-foreground" }, title),
      subtitle
        ? React.createElement("span", { className: "text-caption text-muted-foreground break-all" }, subtitle)
        : null
    )
  );
}

function DesktopShellSettingsPage({ endpoint }) {
  const [state, setState] = React.useState({ loading: true, data: null });

  const reload = React.useCallback(async () => {
    setState((prev) => ({ ...prev, loading: true }));
    try {
      const res = await fetch(`${endpoint}/official.desktop-shell/api/status`, {
        credentials: "include",
      });
      if (!res.ok) {
        setState({ loading: false, data: null });
        return;
      }
      const json = await res.json();
      setState({ loading: false, data: json });
    } catch {
      setState({ loading: false, data: null });
    }
  }, [endpoint]);

  React.useEffect(() => {
    void reload();
  }, [reload]);

  const launchNow = async () => {
    try {
      const res = await fetch(`${endpoint}/official.desktop-shell/api/launch`, {
        method: "POST",
        credentials: "include",
      });
      const json = await res.json();
      if (!res.ok || !json.ok) {
        toast.error(json.error || "打开桌面窗口失败");
        return;
      }
      toast.success(`已通过 ${json.engine} 打开独立桌面窗口`);
    } catch (err) {
      toast.error(err instanceof Error ? err.message : String(err));
    }
  };

  const regenerateLauncher = async () => {
    try {
      const res = await fetch(`${endpoint}/official.desktop-shell/api/create-launcher`, {
        method: "POST",
        credentials: "include",
      });
      const json = await res.json();
      if (!res.ok || !json.ok) {
        toast.error(json.error || "生成启动器失败");
        return;
      }
      toast.success(`已刷新便携桌面启动器：${json.launcherPath}`);
      void reload();
    } catch (err) {
      toast.error(err instanceof Error ? err.message : String(err));
    }
  };

  return React.createElement(
    "div",
    { className: "flex flex-col gap-5" },
    React.createElement(
      SettingsCard,
      { title: "独立桌面窗口壳与冷启动反向唤醒" },
      React.createElement(
        SettingsRow,
        { className: "min-h-12 py-2.5" },
        renderRowLabel(
          "当前窗口宿主引擎",
          state.data?.engineBinary || "基于 Wails v2 的原生无边框窗口（含八边缩放、原生拖拽、主题同步与多窗口，不含系统托盘）"
        ),
        state.loading
          ? React.createElement(Spinner, { className: "size-4" })
          : React.createElement(
              Badge,
              { variant: "secondary" },
              state.data?.engine || "未就绪"
            )
      ),
      React.createElement(
        SettingsRow,
        { className: "min-h-12 py-2.5" },
        renderRowLabel(
          "便携桌面冷启动入口",
          state.data?.launcherPath || "主进程未启动时双击即可自动反向唤醒内核与全部常驻插件"
        ),
        React.createElement(
          "div",
          { className: "flex shrink-0 items-center gap-2" },
          React.createElement(
            Button,
            { size: "sm", variant: "outline", onClick: () => void regenerateLauncher() },
            "刷新启动器"
          ),
          React.createElement(
            Button,
            { size: "sm", onClick: () => void launchNow() },
            "立即打开桌面窗口"
          )
        )
      )
    )
  );
}

export function apply(ctx, rt) {
  const baseEndpoint = (
    rt?.endpoint ||
    ctx.backend?.getConnectionSnapshot?.()?.endpoint ||
    window.location.origin
  ).replace(/\/+$/, "");

  ctx.ui.contribute(settingsPagesList(SETTINGS_DIALOG_IDS.extensions), {
    id: rt?.settingsPageId || "market-plugin:official.desktop-shell",
    group: "extensions",
    order: 63,
    label: "独立桌面窗口壳",
    description: "无边框原生窗口与主进程冷启动反向唤醒",
    mode: "scroll",
    render: () => React.createElement(DesktopShellSettingsPage, { endpoint: baseEndpoint }),
  });
}

export default { id: "market:official.desktop-shell", apply };
