import React, {useMemo} from 'react';

import classNames from 'classnames';

import {Button} from 'primereact/button';
import {Checkbox} from 'primereact/checkbox';
import {Tooltip} from 'primereact/tooltip';

import SBDropdown from '@sb/components/common/sb-dropdown/sb-dropdown';
import SBInput from '@sb/components/common/sb-input/sb-input';
import NodePropertyArray from '@sb/components/editor-page/topology-editor/node-edit-dialog/node-property-table/node-property-array/node-property-array';
import {PropertyIO} from '@sb/lib/node-editor';
import {Choose, If, Otherwise, When} from '@sb/types/control';

interface NodePropertyTableRowProps {
  propertyKey: string;
  property: PropertyIO;

  isKeyEditable?: boolean;
}

const NodePropertyTableRow = (props: NodePropertyTableRowProps) => {
  const dropdownOptions = useMemo(
    () =>
      props.property.availableValues?.map(value => ({
        value,
      })) ?? null,
    [props.property],
  );

  const isInherited = props.property.value === undefined;
  const hasInheritedValue = props.property.inheritedValue !== undefined;

  // A list adds its entries to the inherited ones, so it shows inherited values next to its own
  const showsInheritedValue =
    isInherited || (props.property.isArray && hasInheritedValue);

  // An inherited value is shown as the placeholder, so writing a value doesn't need clearing the field
  const placeholder =
    isInherited && hasInheritedValue
      ? String(props.property.inheritedValue)
      : 'Empty';

  function onTextInputSubmit(value: string): string | null {
    if (props.property.type === 'number') {
      return props.property.onUpdateValue(Number(value));
    } else {
      return props.property.onUpdateValue(value);
    }
  }

  return (
    <tr>
      <td className="sb-property-table-key">
        <div className="sb-property-table-key-content">
          <Choose>
            <When condition={props.isKeyEditable && !isInherited}>
              <SBInput
                key={props.property.key}
                onValueSubmit={props.property.onUpdateKey}
                defaultValue={props.property.key}
                placeholder="Name"
                ariaLabel="Key"
                tooltip={props.property.description}
                inlineError={true}
              />
            </When>
            <Otherwise>
              <span
                id={props.propertyKey}
                className="sb-property-table-key-name"
                data-pr-tooltip={props.property.description}
                data-pr-position="right"
              >
                {props.propertyKey}
              </span>
              <Tooltip target={'#' + props.propertyKey} />
            </Otherwise>
          </Choose>
          <If condition={showsInheritedValue}>
            <span className="sb-property-chip sb-property-chip-inherited">
              Inherited
            </span>
          </If>
          <Choose>
            <When condition={props.property.wasAdded}>
              <span className="sb-property-chip sb-property-chip-new">New</span>
            </When>
            <When condition={props.property.wasEdited}>
              <span className="sb-property-chip sb-property-chip-edited">
                Edited
              </span>
            </When>
          </Choose>
        </div>
      </td>
      <td className="sb-property-table-value">
        <Choose>
          <When condition={props.property.isArray}>
            <NodePropertyArray
              label={props.propertyKey}
              entries={(props.property.value as string[] | undefined) ?? []}
              inheritedEntries={
                (props.property.inheritedValue as string[] | undefined) ?? []
              }
              availableValues={props.property.availableValues}
              onUpdateValue={props.property.onUpdateValue}
              minItems={props.property.minItems ?? 0}
              uniqueItems={props.property.uniqueItems}
            />
          </When>
          <When condition={dropdownOptions}>
            <SBDropdown
              value={(props.property.value as string | undefined) ?? null}
              placeholder={isInherited ? placeholder : undefined}
              options={dropdownOptions!}
              optionLabel="value"
              ariaLabel={props.propertyKey}
              hasFilter={true}
              onValueSubmit={props.property.onUpdateValue}
            />
          </When>
          <When condition={props.property.type === 'boolean'}>
            <Checkbox
              className={classNames({
                'sb-property-table-inherited': isInherited,
              })}
              onChange={e => props.property.onUpdateValue(e.checked!)}
              aria-label={props.propertyKey}
              checked={
                ((props.property.value ??
                  props.property.inheritedValue) as boolean) ?? false
              }
            />
          </When>
          <Otherwise>
            <SBInput
              key={String(props.property.value)}
              onValueSubmit={onTextInputSubmit}
              defaultValue={
                isInherited ? '' : String(props.property.value as string)
              }
              placeholder={placeholder}
              ariaLabel={props.propertyKey}
              keyfilter={props.property.type === 'number' ? 'int' : undefined}
              inlineError={true}
            />
          </Otherwise>
        </Choose>
      </td>
      <td className="sb-property-table-actions">
        <Choose>
          <When condition={isInherited}></When>
          <When condition={hasInheritedValue}>
            <Button
              icon="pi pi-undo"
              className="sb-property-table-action"
              text
              onClick={props.property.onReset}
              tooltip="Reset to the inherited value"
              tooltipOptions={{showDelay: 500}}
              aria-label="Reset property"
            />
          </When>
          <Otherwise>
            <Button
              icon="pi pi-trash"
              className="sb-property-table-action sb-property-table-remove"
              text
              tooltip="Remove property"
              tooltipOptions={{showDelay: 500}}
              onClick={props.property.onReset}
              aria-label="Remove property"
            />
          </Otherwise>
        </Choose>
      </td>
    </tr>
  );
};

export default NodePropertyTableRow;
