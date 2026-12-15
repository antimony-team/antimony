import React, {
  KeyboardEvent,
  MouseEvent,
  ReactElement,
  useCallback,
  useEffect,
  useMemo,
  useRef,
  useState,
} from 'react';

import {Button} from 'primereact/button';
import {IconField} from 'primereact/iconfield';
import {InputIcon} from 'primereact/inputicon';
import {InputText} from 'primereact/inputtext';
import {OverlayPanel} from 'primereact/overlaypanel';

import {NodeEditor} from '@sb/lib/node-editor';
import {useReturnFocus} from '@sb/lib/utils/hooks';
import {matchesSearch} from '@sb/lib/utils/utils';
import {Choose, If, Otherwise, When} from '@sb/types/control';

import NodePropertyTableNewRow from './node-property-table-new-row/node-property-table-new-row';
import NodePropertyTableRow from './node-property-table-row/node-property-table-row';

import './node-property-table.sass';

interface AvailableProperty {
  key: string;
  description?: string;
}

// The row being added, with the key of a property the schema knows or none for a new entry of an object without fixed keys
interface NewEntry {
  propertyKey?: string;
  isNumber?: boolean;
}

interface NodePropertyTableProps {
  nodeEditor: NodeEditor;

  objectKey: string;
  schemaKey: string;

  // The header above the table, which has the add button. Without one, the add button is under the table.
  title?: string;
  isKeyEditable?: boolean;

  keyHeader?: string;
  valueHeader?: string;
  addText?: string;
  emptyText?: string;

  // The only properties that can be added, if not all of the schema's
  allowedProperties?: string[];
}

const NodePropertyTable = (props: NodePropertyTableProps) => {
  // List of available properties or null, if property does not have any restrictions.
  const [availableProperties, setAvailableProperties] = useState<
    AvailableProperty[] | null
  >([]);
  const [propertyQuery, setPropertyQuery] = useState('');
  const [propertyTable, setPropertyTable] = useState<ReactElement[]>([]);
  const [newEntry, setNewEntry] = useState<NewEntry | null>(null);

  const newPropertyOverlayRef = useRef<OverlayPanel>(null);
  const newPropertyInputRef = useRef<HTMLInputElement>(null);
  const newPropertyReturnFocus = useReturnFocus();

  const addText = props.addText ?? 'Add property';

  // The properties that start with the query come first
  const availablePropertiesFiltered = useMemo(() => {
    if (!availableProperties) return null;
    if (!propertyQuery) return availableProperties;

    const query = propertyQuery.toLowerCase();
    return availableProperties
      .filter(property => matchesSearch(property.key, propertyQuery))
      .sort(
        (a, b) =>
          Number(!a.key.toLowerCase().startsWith(query)) -
          Number(!b.key.toLowerCase().startsWith(query)),
      );
  }, [availableProperties, propertyQuery]);

  const onTopologyUpdate = useCallback(() => {
    setPropertyTable([
      ...props.nodeEditor
        .getObjectProperties(props.objectKey, props.schemaKey)
        .entries()
        .map(([index, property]) => (
          <NodePropertyTableRow
            key={index}
            property={property}
            propertyKey={property.key}
            isKeyEditable={props.isKeyEditable}
          />
        )),
    ]);

    setAvailableProperties(
      props.nodeEditor
        .getAvailableProperties(props.objectKey, props.schemaKey)
        ?.filter(key => props.allowedProperties?.includes(key) ?? true)
        .map(key => ({
          key,
          // The schema writes code in Markdown backticks
          description: props.nodeEditor
            .getPropertyDescription(key, props.schemaKey)
            ?.replaceAll('`', ''),
        })) ?? null,
    );
  }, [
    props.isKeyEditable,
    props.nodeEditor,
    props.objectKey,
    props.schemaKey,
    props.allowedProperties,
  ]);

  useEffect(() => {
    props.nodeEditor.onEdit.register(onTopologyUpdate);
    onTopologyUpdate();

    return () => props.nodeEditor.onEdit.unregister(onTopologyUpdate);
  }, [props.nodeEditor, onTopologyUpdate]);

  function onAddPropertyClicked(event: MouseEvent<HTMLButtonElement>) {
    if (!newPropertyOverlayRef) return;

    // An object without a property list gets a row for the new entry
    if (availableProperties === null) {
      setNewEntry({});
      return;
    }

    setPropertyQuery('');
    if (newPropertyOverlayRef.current?.isVisible()) {
      newPropertyOverlayRef.current?.hide();
    } else {
      newPropertyOverlayRef.current?.show(event, event.currentTarget);
      newPropertyInputRef.current?.focus();
    }
  }

  function onAddProperty(key: string) {
    newPropertyOverlayRef.current?.hide();

    // A text property is only written once it has a value, the schema may not accept an empty one
    const type = props.nodeEditor.getPropertyType(key, props.schemaKey);
    if (
      !type.isArray &&
      !type.availableValues &&
      (type.type === 'string' || type.type === 'number')
    ) {
      setNewEntry({propertyKey: key, isNumber: type.type === 'number'});
      return;
    }

    props.nodeEditor.addProperty(key, props.objectKey, props.schemaKey);
  }

  function onAddEntry(key: string, value: string): string | null {
    const error = props.nodeEditor.addProperty(
      key,
      props.objectKey,
      props.schemaKey,
      newEntry?.isNumber ? Number(value) : value,
    );
    if (!error) setNewEntry(null);

    return error;
  }

  function isTaken(key: string) {
    return props.nodeEditor
      .getObjectProperties(props.objectKey, props.schemaKey)
      .some(property => property.key === key && property.value !== undefined);
  }

  function onSearchKeyDown(event: KeyboardEvent<HTMLInputElement>) {
    const first = availablePropertiesFiltered?.[0];
    if (event.key !== 'Enter' || !first) return;

    event.preventDefault();
    onAddProperty(first.key);
  }

  function highlightedKey(key: string) {
    const start = propertyQuery
      ? key.toLowerCase().indexOf(propertyQuery.toLowerCase())
      : -1;
    if (start < 0) return key;

    const end = start + propertyQuery.length;
    return (
      <>
        {key.slice(0, start)}
        <mark>{key.slice(start, end)}</mark>
        {key.slice(end)}
      </>
    );
  }

  const addButton = (
    <If
      condition={availableProperties === null || availableProperties.length > 0}
    >
      <Button
        label={addText}
        icon="pi pi-plus"
        className="sb-property-table-add-button"
        onClick={onAddPropertyClicked}
        text
        aria-label={addText}
      />
    </If>
  );

  return (
    <div className="sb-property-section">
      <If condition={props.title}>
        <div className="sb-node-edit-dialog-section-header">
          <h2>{props.title}</h2>
          <span className="sb-node-edit-dialog-section-count">
            {propertyTable.length}
          </span>
          {addButton}
        </div>
      </If>
      <Choose>
        <When condition={propertyTable.length > 0 || newEntry}>
          <table className="sb-property-table">
            <thead>
              <tr>
                <th scope="col" className="sb-property-table-key">
                  {props.keyHeader ?? 'Property'}
                </th>
                <th scope="col" className="sb-property-table-value">
                  {props.valueHeader ?? 'Value'}
                </th>
                <td className="sb-property-table-actions"></td>
              </tr>
            </thead>
            <tbody>
              {propertyTable}
              <If condition={newEntry}>
                <NodePropertyTableNewRow
                  key={newEntry!.propertyKey}
                  propertyKey={newEntry!.propertyKey}
                  isNumber={newEntry!.isNumber}
                  onAdd={onAddEntry}
                  onCancel={() => setNewEntry(null)}
                  isTaken={isTaken}
                />
              </If>
            </tbody>
          </table>
        </When>
        <Otherwise>
          <p className="sb-property-table-empty">
            {props.emptyText ?? 'Nothing set.'}
          </p>
        </Otherwise>
      </Choose>
      <If condition={!props.title}>{addButton}</If>
      <If condition={availableProperties}>
        <OverlayPanel
          ref={newPropertyOverlayRef}
          className="sb-node-edit-dialog-popover sb-node-new-property-overlay"
          onShow={() => {
            newPropertyReturnFocus.onShow();
            newPropertyInputRef.current?.focus();
          }}
          onHide={() =>
            newPropertyReturnFocus.onHide(
              newPropertyOverlayRef.current?.getElement(),
            )
          }
        >
          <IconField iconPosition="left">
            <InputIcon className="pi pi-search"></InputIcon>
            <InputText
              pt={{
                root: {
                  ref: newPropertyInputRef,
                },
              }}
              placeholder="Search properties"
              aria-label="Search properties"
              value={propertyQuery}
              onChange={e => setPropertyQuery(e.target.value)}
              onKeyDown={onSearchKeyDown}
            />
          </IconField>
          <ul className="sb-node-new-property-list" aria-label="Properties">
            {availablePropertiesFiltered?.map(property => (
              <li key={property.key}>
                <button
                  type="button"
                  className="sb-node-new-property-option"
                  onClick={() => onAddProperty(property.key)}
                >
                  <span className="sb-node-new-property-key">
                    {highlightedKey(property.key)}
                  </span>
                  <If condition={property.description}>
                    <span className="sb-node-new-property-description">
                      {property.description}
                    </span>
                  </If>
                </button>
              </li>
            ))}
          </ul>
          <If condition={availablePropertiesFiltered?.length === 0}>
            <p className="sb-node-new-property-empty">
              No matching properties found
            </p>
          </If>
        </OverlayPanel>
      </If>
    </div>
  );
};

export default NodePropertyTable;
