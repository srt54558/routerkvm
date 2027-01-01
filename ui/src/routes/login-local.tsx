import { EyeIcon } from "@phosphor-icons/react/Eye";
import { EyeSlashIcon } from "@phosphor-icons/react/EyeSlash";
import { useEffect, useRef, useState } from "react";
import { Form, redirect, useActionData, useLoaderData, useSearchParams } from "react-router";
import type { ActionFunction, ActionFunctionArgs, LoaderFunction } from "react-router";

import api from "@/api";
import { clearTargetSelection } from "@/routerkvm/target-selection";
import { DEVICE_API } from "@/ui.config";
import { Button } from "@components/Button";
import ExtLink from "@components/ExtLink";
import Fieldset from "@components/Fieldset";
import { FlowPage } from "@components/FlowPage";
import { InputFieldWithLabel } from "@components/InputField";
import { m } from "@localizations/messages.js";
import { DeviceStatus } from "@routes/welcome-local";

const loader: LoaderFunction = async () => {
  const res = await api
    .GET(`${DEVICE_API}/device/status`)
    .then(res => res.json() as Promise<DeviceStatus>);

  if (!res.isSetup) return redirect("/welcome");

  const deviceRes = await api.GET(`${DEVICE_API}/device`);
  if (deviceRes.ok) {
    if (import.meta.env.VITE_ROUTERKVM_VIEW_ONLY === "1" && (await navigateDedicated()))
      return null;
    return redirect("/");
  }
  if (import.meta.env.VITE_ROUTERKVM_VIEW_ONLY === "1") {
    clearTargetSelection();
  }
  return res;
};

// Dedicated addresses and the management directory are server-owned pages.
// React Router's client redirect would otherwise keep the old SPA mounted.
async function navigateDedicated(): Promise<boolean> {
  const response = await api.GET("/flint/platform");
  if (!response.ok) return false;
  const profile = await response.json();
  if (profile.directoryMode) return false;
  if (typeof profile.dedicatedTarget === "string" && typeof profile.dedicatedMonitor === "string") {
    const query = new URLSearchParams({
      slot: profile.dedicatedTarget,
      monitor: profile.dedicatedMonitor,
    });
    window.location.assign("/?" + query);
    return true;
  }
  return false;
}

const action: ActionFunction = async ({ request }: ActionFunctionArgs) => {
  const formData = await request.formData();
  const password = formData.get("password");

  try {
    const response = await api.POST(`${DEVICE_API}/auth/login-local`, {
      password,
      ...(import.meta.env.VITE_ROUTERKVM_VIEW_ONLY === "1" && formData.get("accessId") ? {accessId:formData.get("accessId")} : {}),
      ...(formData.get("factor") ? { factor: formData.get("factor") } : {}),
    });

    if (response.ok) {
      if (import.meta.env.VITE_ROUTERKVM_VIEW_ONLY === "1") {
        if (await navigateDedicated()) return null;
        const profile = await api.GET("/flint/platform");
        if (profile.ok) {
          const metadata = await profile.json();
          if (!metadata.directoryMode && metadata.onboarding)
            return redirect("/settings/access/local-auth?first=1");
        }
      }
      return redirect("/");
    } else if (response.status === 429) {
      // Rate limited - extract retry time from response
      const data = await response.json();
      const retryAfter = data.retry_after || 60;
      const minutes = Math.ceil(retryAfter / 60);
      return { error: m.local_auth_error_rate_limited({ minutes: minutes.toString() }) };
    } else {
      if (import.meta.env.VITE_ROUTERKVM_VIEW_ONLY === "1" && response.status === 401) {
        const denied = await response.json().catch(() => ({}));
        if (denied.code === "factor_required")
          return {
            error: "Enter your authenticator code or an unused recovery code.",
            factorRequired: true,
          };
      }
      return { error: m.invalid_password() };
    }
  } catch (error) {
    console.error(error);
    return { error: m.login_error() };
  }
};

export default function LoginLocalRoute() {
  const { sku, surface } = useLoaderData() as DeviceStatus & {surface?: string};
  const [delegated,setDelegated]=useState(false);
  const actionData = useActionData() as { error?: string; factorRequired?: boolean } | undefined;
  const [showPassword, setShowPassword] = useState(false);
  const [showFactor, setShowFactor] = useState(false);
  const factorInput = useRef<HTMLInputElement>(null);
  const [searchParams] = useSearchParams();
  useEffect(() => {
    if (actionData?.factorRequired) setShowFactor(true);
  }, [actionData?.factorRequired]);
  useEffect(() => {
    if (showFactor) factorInput.current?.focus();
  }, [showFactor]);
  const sessionExpired = searchParams.get("reason") === "session_expired";

  return (
    <FlowPage
      title={import.meta.env.VITE_ROUTERKVM_VIEW_ONLY==="1"?(surface==="manager"?"Sign in to the manager":"Sign in to this KVM"):m.login_welcome_back()}
      sku={sku ?? "jetkvm"}
      description={
        import.meta.env.VITE_ROUTERKVM_VIEW_ONLY === "1"
          ? (surface==="manager"?"Use the installation owner password.":delegated?"Use the access ID and password shared for this KVM.":"Use the installation owner password to open this console.")
          : m.login_enter_password_description()
      }
      footer={
        import.meta.env.VITE_ROUTERKVM_VIEW_ONLY === "1" ? (
          <span>RouterKVM · Private local console</span>
        ) : (
          <ExtLink
            href="https://jetkvm.com/docs/networking/local-access#reset-password"
            className="hover:underline"
          >
            {m.login_forgot_password()}
          </ExtLink>
        )
      }
    >
      {sessionExpired && (
        <p className="text-[13px] font-medium text-amber-700 dark:text-amber-400">
          {m.login_session_expired()}
        </p>
      )}
      <Fieldset>
        <Form method="POST" className="space-y-4">
          {import.meta.env.VITE_ROUTERKVM_VIEW_ONLY==="1" && surface==="console" && <><Button size="SM" theme="blank" text={delegated?"Use owner sign-in":"Use separate console access"} onClick={()=>{setDelegated(!delegated);setShowFactor(false);}}/>{delegated&&<InputFieldWithLabel label="Access name or ID" name="accessId" autoComplete="username" required size="LG"/>}</>}
          <InputFieldWithLabel
            label={m.login_password_label()}
            type={showPassword ? "text" : "password"}
            name="password"
            autoComplete="current-password"
            placeholder={m.login_enter_password()}
            size="LG"
            autoFocus
            error={actionData?.factorRequired ? undefined : actionData?.error}
            TrailingElm={
              <div
                onClick={() => setShowPassword(!showPassword)}
                className="pointer-events-auto cursor-pointer text-ink-subtle"
                role="switch"
                aria-checked={showPassword}
              >
                {showPassword ? (
                  <EyeIcon className="size-4" />
                ) : (
                  <EyeSlashIcon className="size-4" />
                )}
              </div>
            }
          />
          {import.meta.env.VITE_ROUTERKVM_VIEW_ONLY === "1" &&
            !delegated && (showFactor ? (
              <InputFieldWithLabel
                label="Authenticator or recovery code"
                ref={factorInput}
                name="factor"
                type="text"
                autoComplete="one-time-code"
                maxLength={64}
                size="LG"
                error={actionData?.factorRequired ? actionData.error : undefined}
              />
            ) : (
              <Button
                size="SM"
                theme="blank"
                text="Use an authenticator or recovery code"
                aria-expanded={false}
                onClick={() => setShowFactor(true)}
              />
            ))}
          <Button
            size="LG"
            theme="primary"
            fullWidth
            textAlign="center"
            type="submit"
            text={m.log_in()}
          />
        </Form>
      </Fieldset>
    </FlowPage>
  );
}

LoginLocalRoute.loader = loader;
LoginLocalRoute.action = action;
