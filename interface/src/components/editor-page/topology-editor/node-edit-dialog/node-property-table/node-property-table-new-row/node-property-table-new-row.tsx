import React, {FocusEvent, KeyboardEvent, useRef, useState} from 'react';

import SBInput, {SBInputRef} from '@sb/components/common/sb-input/sb-input';

interface NodePropertyTableNewRowProps {
  // Adds the entry, returns the error if its value is rejected
  onAdd: (key: string, value: string) => string | null;
  onCancel: () => void;

  isTaken: (key: string) => boolean;
}

/*
 * The row of an entry the user is adding to an object without fixed keys, like the environment
 * variables. The entry is only written once it has a name, an empty key isn't a valid entry.
 */
const NodePropertyTableNewRow = (props: NodePropertyTableNewRowProps) => {
  const [key, setKey] = useState('');
  const [value, setValue] = useState('');
  const keyRef = useRef<SBInputRef>(null);
  const valueRef = useRef<SBInputRef>(null);

  function onKeySubmit(newKey: string, isImplicit: boolean) {
    if (props.isTaken(newKey)) return `${newKey} is already set`;

    setKey(newKey);
    if (!isImplicit) valueRef.current?.input.current?.focus();
    return null;
  }

  function add(entryValue: string) {
    if (!key) {
      keyRef.current?.input.current?.focus();
      return 'The entry needs a name';
    }

    return props.onAdd(key, entryValue);
  }

  // Leaving the row adds the entry, or drops it if nothing was written
  function onBlur(event: FocusEvent<HTMLTableRowElement>) {
    if (event.currentTarget.contains(event.relatedTarget)) return;

    if (!key && !value) {
      props.onCancel();
    } else if (key && !props.isTaken(key)) {
      const error = props.onAdd(key, value);
      if (error) valueRef.current?.setValidationError(error);
    }
  }

  function onKeyDown(event: KeyboardEvent<HTMLTableRowElement>) {
    if (event.key === 'Escape') {
      event.stopPropagation();
      props.onCancel();
    }
  }

  return (
    <tr onBlur={onBlur} onKeyDown={onKeyDown}>
      <td className="sb-property-table-key">
        <SBInput
          ref={keyRef}
          placeholder="Name"
          ariaLabel="Name of the new entry"
          autoFocus={true}
          inlineError={true}
          onValueChange={value => setKey(value)}
          onValueSubmit={onKeySubmit}
        />
      </td>
      <td className="sb-property-table-value">
        <SBInput
          ref={valueRef}
          placeholder="Value"
          ariaLabel="Value of the new entry"
          inlineError={true}
          onValueChange={setValue}
          onValueSubmit={(entryValue, isImplicit) =>
            isImplicit ? null : add(entryValue)
          }
        />
      </td>
      <td className="sb-property-table-actions"></td>
    </tr>
  );
};

export default NodePropertyTableNewRow;
