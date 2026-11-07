import { useId } from "react";
import {
  Card,
  Flex,
  SegmentedControl,
  StatusBadge,
  TextInput,
} from "../../components";
import { Page } from "../../containers";
import { useTheme, type ThemePreference } from "../../hooks/useTheme";

function isThemePreference(value: string): value is ThemePreference {
  return value === "light" || value === "dark" || value === "system";
}

function SettingsPage() {
  const { preference, setTheme } = useTheme();
  const themeLabelId = useId();

  return (
    <Page
      title="Settings"
      breadcrumb={[
        { label: "Postkeep", href: "/" },
        { label: "Settings", href: "/settings" },
      ]}
      aside={<StatusBadge color="success">Live</StatusBadge>}
    >
      <Flex direction="column" gap="medium">
        <Card title="General">
          <Flex
            direction="row"
            justify="between"
            align="center"
            width="100%"
            gap="medium"
          >
            <p id={themeLabelId}>Theme</p>
            <SegmentedControl
              aria-labelledby={themeLabelId}
              value={preference}
              onValueChange={(value) => {
                if (isThemePreference(value)) setTheme(value);
              }}
              options={[
                { value: "light", label: "Light", icon: <SunIcon /> },
                { value: "dark", label: "Dark", icon: <MoonIcon /> },
                { value: "system", label: "System", icon: <ScreenIcon /> },
              ]}
            />
          </Flex>
        </Card>
        <Card title="Retention">
          <Flex
            direction="column"
            justify="between"
            align="start"
            width="100%"
            gap="medium"
          >
            <TextInput placeholder="Retention" />
            <p>
              Events older than 7 days are purged in small batches, together
              with their finished jobs and attempt history. Replay is only
              possible inside this window.
            </p>
            <small>Last purge 14:00 · removed 1,104 events</small>
          </Flex>
        </Card>
        <Card title="Access">
          <dl>
            <dt>Auth mode</dt>
            <dd>Basic auth (user: stefan) - or none for local user</dd>
            <dt>Listen address</dt>
            <dd>0.0.0.0:8080</dd>
          </dl>
        </Card>
        <Card title="Server & build">
          <dl>
            <dt>Version</dt>
            <dd>0.1.0</dd>
            <dt>Storage</dt>
            <dd>SQLite - /var/lib/postkeep/postkeep.db</dd>
            <dt>Body-size limit</dt>
            <dd>1MB</dd>
            <dt>Live updates</dt>
            <dd>Server-sent events - connected</dd>
          </dl>
        </Card>
      </Flex>
    </Page>
  );
}

function SunIcon() {
  return (
    <svg viewBox="0 0 14 14" aria-hidden="true">
      <circle
        cx="7"
        cy="7"
        r="2.25"
        fill="none"
        stroke="currentColor"
        strokeWidth="1.4"
      />
      <path
        d="M7 1.2v1.5M7 11.3v1.5M1.2 7h1.5M11.3 7h1.5M2.9 2.9l1.05 1.05M10.05 10.05l1.05 1.05M11.1 2.9 10.05 3.95M3.95 10.05 2.9 11.1"
        fill="none"
        stroke="currentColor"
        strokeWidth="1.4"
        strokeLinecap="round"
      />
    </svg>
  );
}

function MoonIcon() {
  return (
    <svg viewBox="0 0 14 14" aria-hidden="true">
      <path
        fill="currentColor"
        d="M8.15 1.35a5.05 5.05 0 1 0 4.55 7.55A4.35 4.35 0 1 1 8.15 1.35z"
      />
    </svg>
  );
}

function ScreenIcon() {
  return (
    <svg viewBox="0 0 14 14" aria-hidden="true">
      <rect
        x="1.4"
        y="2"
        width="11.2"
        height="7.2"
        rx="1.2"
        fill="none"
        stroke="currentColor"
        strokeWidth="1.4"
      />
      <path
        d="M5.2 12.3h3.6M7 9.2v3.1"
        fill="none"
        stroke="currentColor"
        strokeWidth="1.4"
        strokeLinecap="round"
      />
    </svg>
  );
}

export default SettingsPage;
