import { useCallback, useEffect, useState } from "react";
import { useNavigate } from "react-router";

import notifications from "@/notifications";
import { routerKVMProfile } from "@/routerkvm/transport";
import { Panel } from "@components/Card";
import { InlineError } from "@components/InlineError";
import { usePopoverClose } from "@components/Popover";
import { SettingsPageHeader } from "@components/SettingsPageheader";
import { useRTCStore } from "@hooks/stores";
import { JsonRpcResponse, useJsonRpc } from "@hooks/useJsonRpc";
import { m } from "@localizations/messages.js";

import AddDeviceForm from "./AddDeviceForm";
import DeviceList, { StoredDevice } from "./DeviceList";
import EmptyStateCard from "./EmptyStateCard";

export default function WakeOnLanModal({ targetSlot }: { targetSlot?: string } = {}) {
  const [storedDevices, setStoredDevices] = useState<StoredDevice[]>([]);
  const [showAddForm, setShowAddForm] = useState(false);
  const { rpcDataChannel } = useRTCStore();
  const { send } = useJsonRpc();
  const close = usePopoverClose();
  const navigate = useNavigate();
  const [loading, setLoading] = useState(false);
  const [errorMessage, setErrorMessage] = useState<string | null>(null);
  const [addDeviceErrorMessage, setAddDeviceErrorMessage] = useState<string | null>(null);

  const onSendMagicPacket = useCallback(
    (macAddress: string, broadcastIP?: string) => {
      setErrorMessage(null);
      if (!routerKVMProfile && rpcDataChannel?.readyState !== "open") return;

      if (targetSlot !== undefined) {
        setLoading(true);
        void fetch("/routerkvm/integrations/wake?target=" + encodeURIComponent(targetSlot), {
          method: "POST",
        })
          .then(async r => {
            if (!r.ok) throw Error((await r.text()).slice(0, 200));
            notifications.success(m.wake_on_lan_magic_sent_success());
            close();
          })
          .catch(e =>
            setErrorMessage(e instanceof Error ? e.message : m.wake_on_lan_failed_send_magic()),
          )
          .finally(() => setLoading(false));
        return;
      }
      const params: Record<string, string> = { macAddress };
      if (broadcastIP) {
        params.broadcastIP = broadcastIP;
      }

      send("sendWOLMagicPacket", params, (resp: JsonRpcResponse) => {
        if ("error" in resp) {
          const isInvalid = resp.error.data?.includes("invalid MAC address");
          if (isInvalid) {
            setErrorMessage(m.wake_on_lan_invalid_mac());
          } else {
            setErrorMessage(m.wake_on_lan_failed_send_magic());
          }
        } else {
          notifications.success(m.wake_on_lan_magic_sent_success());
          close();
        }
      });
    },
    [close, rpcDataChannel?.readyState, send, targetSlot],
  );

  const syncStoredDevices = useCallback(() => {
    send("getWakeOnLanDevices", {}, (resp: JsonRpcResponse) => {
      if ("result" in resp) {
        setStoredDevices(resp.result as StoredDevice[]);
      } else {
        console.error("Failed to load Wake-on-LAN devices:", resp.error);
      }
    });
  }, [send, setStoredDevices]);

  // Load stored devices from the backend
  useEffect(() => {
    if (targetSlot === undefined) {
      syncStoredDevices();
      return;
    }
    const c = new AbortController();
    setLoading(true);
    setErrorMessage(null);
    setStoredDevices([]);
    void fetch("/routerkvm/targets", { signal: c.signal, cache: "no-store" })
      .then(async r => {
        if (!r.ok) throw Error("Target profile unavailable");
        const { profiles } = (await r.json()) as {
          profiles: { id: string; name: string; wakeMac?: string; replaces?: string }[];
        };
        const p = profiles.find(t => t.id === targetSlot);
        if (!p || profiles.some(t => t.replaces === p.id))
          throw Error("Target is unavailable or parked");
        if (!c.signal.aborted)
          setStoredDevices(p.wakeMac ? [{ name: p.name, macAddress: p.wakeMac }] : []);
      })
      .catch(e => {
        if (!c.signal.aborted) setErrorMessage(e.message);
      })
      .finally(() => {
        if (!c.signal.aborted) setLoading(false);
      });
    return () => c.abort();
  }, [syncStoredDevices, targetSlot]);
  const editTargets = () => {
    close();
    void navigate("/settings/targets?panel=profile");
  };

  const onDeleteDevice = useCallback(
    (index: number) => {
      const updatedDevices = storedDevices.filter((_, i) => i !== index);

      send(
        "setWakeOnLanDevices",
        { params: { devices: updatedDevices } },
        (resp: JsonRpcResponse) => {
          if ("error" in resp) {
            console.error("Failed to update Wake-on-LAN devices:", resp.error);
          } else {
            syncStoredDevices();
          }
        },
      );
    },
    [send, storedDevices, syncStoredDevices],
  );

  const onAddDevice = useCallback(
    (name: string, macAddress: string, broadcastIP?: string) => {
      if (!name || !macAddress) return;
      const newDevice: StoredDevice = { name, macAddress };
      if (broadcastIP) newDevice.broadcastIP = broadcastIP;
      const updatedDevices = [...storedDevices, newDevice];
      send(
        "setWakeOnLanDevices",
        { params: { devices: updatedDevices } },
        (resp: JsonRpcResponse) => {
          if ("error" in resp) {
            console.error("Failed to add Wake-on-LAN device:", resp.error);
            setAddDeviceErrorMessage(m.wake_on_lan_failed_add_device());
          } else {
            setShowAddForm(false);
            syncStoredDevices();
          }
        },
      );
    },
    [send, storedDevices, syncStoredDevices],
  );

  return (
    <Panel>
      <div data-stagger className="space-y-4 p-4">
        <SettingsPageHeader title={m.wake_on_lan()} description={m.wake_on_lan_description()} />

        {loading ? (
          <p role="status" className="text-sm text-ink-subtle">
            Loading target…
          </p>
        ) : errorMessage && !storedDevices.length ? (
          <InlineError text={errorMessage} />
        ) : showAddForm ? (
          <AddDeviceForm
            setShowAddForm={setShowAddForm}
            errorMessage={addDeviceErrorMessage}
            setErrorMessage={setAddDeviceErrorMessage}
            onAddDevice={onAddDevice}
          />
        ) : storedDevices.length === 0 ? (
          <EmptyStateCard
            onClose={close}
            setShowAddForm={targetSlot !== undefined ? editTargets : setShowAddForm}
          />
        ) : (
          <DeviceList
            storedDevices={storedDevices}
            errorMessage={errorMessage}
            onSendMagicPacket={onSendMagicPacket}
            onDeleteDevice={targetSlot !== undefined ? undefined : onDeleteDevice}
            onClose={close}
            setShowAddForm={targetSlot !== undefined ? editTargets : setShowAddForm}
            editTarget={targetSlot !== undefined}
          />
        )}
      </div>
    </Panel>
  );
}
