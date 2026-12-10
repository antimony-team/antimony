import React, {FocusEvent, KeyboardEvent, useRef, useState} from 'react';

import SBInput, {SBInputRef} from '@sb/components/common/sb-input/sb-input';
import {Choose, Otherwise, When} from '@sb/types/control';

interface NodePropertyTableNewRowProps {
  // The key of a property the schema knows, the row then only asks for its value
  propertyKey?: string;
  isNumber?: boolean;

  // Adds the entry, returns the error if its value is rejected
  onAdd: (key: string, value: string) => string | null;
  onCancel: () => void;

  isTaken: (key: string) => boolean;
}

/*
 * The row of an entry the user is adding, which is only written once it has what it needs. An entry
 * of an object without fixed keys, like the environment variables, needs a name. A property the
 * schema knows needs a value, the schema may not accept an empty one.
 */
const NodePropertyTableNewRow = (props: NodePropertyTableNewRowProps) => {
  const [key, setKey] = useState(props.propertyKey ?? '');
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
    if (props.propertyKey && !entryValue) return null;

    return props.onAdd(key, entryValue);
  }

  // Leaving the row adds the entry, or drops it if nothing was written
  function onBlur(event: FocusEvent<HTMLTableRowElement>) {
    if (event.currentTarget.contains(event.relatedTarget)) return;

    const isEmpty = props.propertyKey ? !value : !key && !value;
    if (isEmpty) {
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
        <Choose>
          <When condition={props.propertyKey}>
            <div className="sb-property-table-key-content">
              <span className="sb-property-table-key-name">
                {props.propertyKey}
              </span>
            </div>
          </When>
          <Otherwise>
            <SBInput
              ref={keyRef}
              placeholder="Name"
              ariaLabel="Name of the new entry"
              autoFocus={true}
              inlineError={true}
              onValueChange={value => setKey(value)}
              onValueSubmit={onKeySubmit}
            />
          </Otherwise>
        </Choose>
      </td>
      <td className="sb-property-table-value">
        <SBInput
          ref={valueRef}
          placeholder="Value"
          ariaLabel={props.propertyKey ?? 'Value of the new entry'}
          autoFocus={props.propertyKey !== undefined}
          keyfilter={props.isNumber ? 'int' : undefined}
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
