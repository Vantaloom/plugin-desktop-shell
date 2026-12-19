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

function DesktopShellSettingsPage({ endpoint }) {
  const [state, setState] = React.useState({ loading: true, data: null });

  const reload = React.useCallback(async () => {
    setState((prev) => ({ ...prev, loading: true }));
    try {
      const res = await fetch(`${endpoint}/official.desktop-shell/api/status`);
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
    { className: "space-y-4" },
    React.createElement(
      SettingsCard,
      {
        title: "独立桌面窗口壳与冷启动反向唤醒",
        description:
          "主守护进程未启动时，直接运行便携目录内的桌面壳启动器即可自动拉起内核与全部常驻插件，并在就绪后弹出无边框应用窗口。",
      },
      React.createElement(
        SettingsRow,
        null,
        React.createElement(SettingsRowLabel, {
          title: "当前窗口宿主引擎",
          description: state.data?.engineBinary || "自动选用系统内置无边框应用容器，零额外数百兆运行时体积",
        }),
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
        null,
        React.createElement(SettingsRowLabel, {
          title: "便携桌面冷启动入口",
          description: state.data?.launcherPath || "随便携根目录移动自动保持相对路径有效",
        }),
        React.createElement(
          "div",
          { className: "flex items-center gap-2" },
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
  ctx.ui.contribute(settingsPagesList(SETTINGS_DIALOG_IDS.extensions), {
    id: "official-desktop-shell",
    group: "extensions",
    order: 63,
    label: "独立桌面窗口壳",
    description: "无边框原生窗口与主进程冷启动反向唤醒",
    mode: "scroll",
    render: () => React.createElement(DesktopShellSettingsPage, { endpoint: rt.endpoint }),
  });
}
