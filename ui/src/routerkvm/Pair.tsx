import { Select } from "@components/Select";

import { key, description, type Binding, type Candidate } from "./target-model";

export default function Pair({
  kind,
  value,
  inventory,
  onChange,
  label,
}: {
  kind: string;
  value?: Binding;
  inventory: Candidate[];
  onChange: (value?: Binding) => void;
  label: string;
}) {
  const choices = inventory.filter(x => x.kind === kind);
  return (
    <Select
      size="SM"
      aria-label={label}
      value={key(value)}
      options={[
        { value: "", label: "Not paired" },
        ...(value && !choices.some(x => key(x) === key(value))
          ? [{ value: key(value), label: "Disconnected · " + description(value) }]
          : []),
        ...choices.map(x => ({ value: key(x), label: description(x) })),
      ]}
      onChange={choice => {
        const b = choices.find(x => key(x) === choice);
        onChange(
          b
            ? {
                controller: b.controller,
                path: b.path,
                interface: b.interface,
                vidpid: b.vidpid,
                serial: b.serial,
              }
            : undefined,
        );
      }}
    />
  );
}
