import React, {KeyboardEvent, useMemo, useRef, useState} from 'react';

import classNames from 'classnames';

import {Button} from 'primereact/button';
import {IconField} from 'primereact/iconfield';
import {InputIcon} from 'primereact/inputicon';
import {InputText} from 'primereact/inputtext';
import {OverlayPanel} from 'primereact/overlaypanel';

import {useReturnFocus} from '@sb/lib/utils/hooks';
import {matchesSearch} from '@sb/lib/utils/utils';
import {Choose, If, Otherwise, When} from '@sb/types/control';

import './node-property-array.sass';

interface NodePropertyArrayProps {
  // The key of the property, names the list
  label: string;
  entries: string[];

  // The inherited entries the node adds its entries to
  inheritedEntries: string[];

  // The values an entry can have, any text if not set
  availableValues?: string[];
  minItems: number;
  uniqueItems?: boolean;

  onUpdateValue: (entries: string[]) => string | null;
}

const NodePropertyArray = (props: NodePropertyArrayProps) => {
  const [editingIndex, setEditingIndex] = useState<number | null>(null);
  const [isAdding, setAdding] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [duplicate, setDuplicate] = useState<string | null>(null);
  const [valueQuery, setValueQuery] = useState('');

  const valueMenuRef = useRef<OverlayPanel>(null);
  const valueSearchRef = useRef<HTMLInputElement>(null);
  const valueMenuReturnFocus = useReturnFocus();

  const canRemove = props.entries.length > props.minItems;

  const remainingValues = useMemo(
    () =>
      props.availableValues?.filter(
        value =>
          !props.entries.includes(value) &&
          !props.inheritedEntries.includes(value) &&
          matchesSearch(value, valueQuery),
      ) ?? null,
    [props.availableValues, props.entries, props.inheritedEntries, valueQuery],
  );

  function isDuplicate(value: string, index?: number) {
    return (
      props.uniqueItems &&
      (props.inheritedEntries.includes(value) ||
        props.entries.some((entry, i) => entry === value && i !== index))
    );
  }

  function update(entries: string[]) {
    const updateError = props.onUpdateValue(entries);
    setError(updateError);
    setDuplicate(null);

    return updateError === null;
  }

  function rejectDuplicate(value: string) {
    setError(`${value} is already in the list`);
    setDuplicate(value);
  }

  function stopAdding() {
    setAdding(false);
    setError(null);
    setDuplicate(null);
  }

  function onAddSubmit(value: string, isImplicit: boolean) {
    if (!value) {
      if (isImplicit) stopAdding();
      return false;
    }

    if (isDuplicate(value)) {
      rejectDuplicate(value);
      return false;
    }

    if (!update([...props.entries, value])) return false;
    if (isImplicit) setAdding(false);
    return true;
  }

  function stopEditing() {
    setEditingIndex(null);
    setError(null);
    setDuplicate(null);
  }

  function onEditSubmit(index: number, value: string) {
    // An emptied entry is removed, unless the list can't get shorter
    if (!value && canRemove) {
      if (!update(props.entries.toSpliced(index, 1))) return false;
    } else if (value && value !== props.entries[index]) {
      if (isDuplicate(value, index)) {
        rejectDuplicate(value);
        return false;
      }
      if (!update(props.entries.with(index, value))) return false;
    }

    stopEditing();
    return true;
  }

  // An entry without a value is a field to fill in, entries of a fixed set of values are only removed
  function isOpen(entry: string, index: number) {
    return !props.availableValues && (editingIndex === index || entry === '');
  }

  function onRemove(index: number) {
    update(props.entries.toSpliced(index, 1));
  }

  function onOpenValueMenu(event: React.MouseEvent<HTMLButtonElement>) {
    setValueQuery('');
    valueMenuRef.current?.toggle(event, event.currentTarget);
  }

  function onSelectValue(value: string) {
    update([...props.entries, value]);
    setValueQuery('');
    valueSearchRef.current?.focus();
  }

  function onValueSearchKeyDown(event: KeyboardEvent<HTMLInputElement>) {
    const first = remainingValues?.[0];
    if (event.key !== 'Enter' || !first) return;

    event.preventDefault();
    onSelectValue(first);
  }

  return (
    <div className="sb-property-array">
      <div
        className="sb-property-array-entries"
        role="group"
        aria-label={props.label}
      >
        {props.inheritedEntries.map(entry => (
          <span
            key={`inherited-${entry}`}
            className={classNames(
              'sb-property-array-chip sb-property-array-chip-inherited',
              {'sb-property-array-chip-duplicate': duplicate === entry},
            )}
            title="Inherited"
          >
            <span className="sb-property-array-chip-value">{entry}</span>
          </span>
        ))}
        {props.entries.map((entry, index) => (
          <React.Fragment key={index}>
            <Choose>
              <When condition={isOpen(entry, index)}>
                <EntryInput
                  defaultValue={entry}
                  ariaLabel={`Entry ${index + 1}`}
                  isInvalid={editingIndex === index && error !== null}
                  autoFocus={editingIndex === index}
                  onSubmit={value => onEditSubmit(index, value)}
                  onCancel={stopEditing}
                />
              </When>
              <Otherwise>
                <span
                  className={classNames('sb-property-array-chip', {
                    'sb-property-array-chip-duplicate': duplicate === entry,
                  })}
                >
                  <Choose>
                    <When condition={props.availableValues}>
                      <span className="sb-property-array-chip-value">
                        {entry}
                      </span>
                    </When>
                    <Otherwise>
                      <button
                        type="button"
                        className="sb-property-array-chip-value"
                        aria-label={`Edit ${entry}`}
                        title={entry}
                        onClick={() => setEditingIndex(index)}
                      >
                        {entry}
                      </button>
                    </Otherwise>
                  </Choose>
                  <If condition={canRemove}>
                    <button
                      type="button"
                      className="sb-property-array-chip-remove"
                      aria-label={`Remove ${entry}`}
                      onClick={() => onRemove(index)}
                    >
                      <i className="pi pi-times" />
                    </button>
                  </If>
                </span>
              </Otherwise>
            </Choose>
          </React.Fragment>
        ))}
        <Choose>
          <When condition={isAdding}>
            <EntryInput
              defaultValue=""
              ariaLabel="New entry"
              isInvalid={error !== null}
              autoFocus={true}
              onSubmit={onAddSubmit}
              onCancel={stopAdding}
            />
          </When>
          <When
            condition={
              !props.availableValues ||
              props.availableValues.some(
                value =>
                  !props.entries.includes(value) &&
                  !props.inheritedEntries.includes(value),
              )
            }
          >
            <Button
              icon="pi pi-plus"
              className="sb-property-array-add"
              aria-label="Add entry"
              onClick={event =>
                props.availableValues ? onOpenValueMenu(event) : setAdding(true)
              }
            />
          </When>
        </Choose>
      </div>
      <If condition={error}>
        <small className="sb-input-error-text" role="alert">
          {error}
        </small>
      </If>
      <If condition={props.availableValues}>
        <OverlayPanel
          ref={valueMenuRef}
          className="sb-node-edit-dialog-popover sb-node-new-property-overlay sb-property-array-menu"
          onShow={() => {
            valueMenuReturnFocus.onShow();
            valueSearchRef.current?.focus();
          }}
          onHide={() =>
            valueMenuReturnFocus.onHide(valueMenuRef.current?.getElement())
          }
        >
          <IconField iconPosition="left">
            <InputIcon className="pi pi-search"></InputIcon>
            <InputText
              pt={{root: {ref: valueSearchRef}}}
              placeholder="Search values"
              aria-label="Search values"
              value={valueQuery}
              onChange={e => setValueQuery(e.target.value)}
              onKeyDown={onValueSearchKeyDown}
            />
          </IconField>
          <ul className="sb-node-new-property-list" aria-label="Values">
            {remainingValues?.map(value => (
              <li key={value}>
                <button
                  type="button"
                  className="sb-node-new-property-option"
                  onClick={() => onSelectValue(value)}
                >
                  <span className="sb-node-new-property-key">{value}</span>
                </button>
              </li>
            ))}
          </ul>
          <If condition={remainingValues?.length === 0}>
            <p className="sb-node-new-property-empty">No values left</p>
          </If>
        </OverlayPanel>
      </If>
    </div>
  );
};

interface EntryInputProps {
  defaultValue: string;
  ariaLabel: string;
  isInvalid: boolean;
  autoFocus: boolean;

  // Takes the value, returns whether it was taken. Enter submits with isImplicit false, leaving the field with true.
  onSubmit: (value: string, isImplicit: boolean) => boolean;
  onCancel: () => void;
}

// The field of an entry that is added or edited, it grows with its value
const EntryInput = (props: EntryInputProps) => {
  const [value, setValue] = useState(props.defaultValue);

  // Escape closes the field, the blur that may follow must not submit it
  const isCancelled = useRef(false);

  function onKeyDown(event: KeyboardEvent<HTMLInputElement>) {
    if (event.key === 'Enter') {
      event.preventDefault();
      if (props.onSubmit(value.trim(), false)) setValue('');
    } else if (event.key === 'Escape') {
      event.stopPropagation();
      isCancelled.current = true;
      props.onCancel();
    }
  }

  return (
    <InputText
      className={classNames('sb-property-array-input', {
        'p-invalid': props.isInvalid,
      })}
      value={value}
      size={Math.max(value.length, 12)}
      placeholder="Value"
      aria-label={props.ariaLabel}
      autoFocus={props.autoFocus}
      onChange={e => setValue(e.target.value)}
      onKeyDown={onKeyDown}
      onBlur={() => {
        if (!isCancelled.current) props.onSubmit(value.trim(), true);
      }}
    />
  );
};

export default NodePropertyArray;
