import React, {
  FocusEvent,
  forwardRef,
  KeyboardEvent,
  RefObject,
  useId,
  useImperativeHandle,
  useRef,
  useState,
} from 'react';

import classNames from 'classnames';
import {Tooltip, TooltipRefProps} from 'react-tooltip';

import {InputText} from 'primereact/inputtext';
import {KeyFilterType} from 'primereact/keyfilter';

import {Choose, If, Otherwise, When} from '@sb/types/control';

import './sb-input.sass';

export interface SBInputRef {
  setValidationError: (msg: string | null) => void;
  input: RefObject<HTMLInputElement | null>;
}

interface SBInputProps {
  id?: string;
  label?: string;
  ariaLabel?: string;
  isHidden?: boolean;
  fullyTransparent?: boolean;

  wasEdited?: boolean;
  defaultValue?: string | null;
  placeholder?: string;

  keyfilter?: KeyFilterType;
  tooltip?: string;
  autoFocus?: boolean;
  autoComplete?: string;
  invalid?: boolean;

  // Shows the value without letting it be changed
  disabled?: boolean;

  // Shows the error of a rejected value under the input, instead of in a tooltip next to it
  inlineError?: boolean;

  // A fixed text in front of the input that isn't part of the value
  prefix?: string;

  doubleClick?: boolean;
  ignoreBlurSubmit?: boolean;
  type?: React.HTMLInputTypeAttribute;

  // Called on every change of the input, unlike onValueSubmit
  onValueChange?: (value: string) => void;
  onValueSubmit?: (
    value: string,
    isImplicit: boolean,
  ) => Promise<string | null | void> | string | null | void;
}

const SBInput = forwardRef<SBInputRef, SBInputProps>((props, ref) => {
  const [isEditing, setEditing] = useState(false);
  const [content, setContent] = useState(props.defaultValue);
  const [validationError, setValidationError] = useState<string | null>(null);
  const inputId = useId();

  const inputFieldRef = useRef<HTMLInputElement>(null);
  const tooltipRef = useRef<TooltipRefProps>(null);

  useImperativeHandle(ref, () => {
    return {
      setValidationError(msg: string | null) {
        setValidationError(msg);
      },
      input: inputFieldRef,
    };
  }, []);

  function onValueSubmit(value: string, isImplicit: boolean) {
    if (!props.onValueSubmit || (isImplicit && value === props.defaultValue)) {
      setEditing(false);
      return;
    }

    void Promise.resolve(props.onValueSubmit(value, isImplicit)).then(error => {
      if (error) {
        setValidationError(error);
      } else {
        setEditing(false);
      }
    });
  }

  function onBlur(event: FocusEvent<HTMLInputElement>) {
    if (props.ignoreBlurSubmit) {
      setEditing(false);
      setContent(props.defaultValue);
      return;
    }

    onValueSubmit(event.target.value, true);
  }

  function onKeyDown(event: KeyboardEvent<HTMLInputElement>) {
    if (event.key === 'Enter') {
      onValueSubmit((event.target as HTMLInputElement).value, false);
    } else {
      setValidationError(null);
    }
  }

  function onSingleClick() {
    if (props.doubleClick) return;
    onEnterEditing();
  }

  function onEnterEditing() {
    if (validationError === null) {
      setEditing(true);
    }
  }

  const inputField = (
    <InputText
      ref={inputFieldRef}
      id={props.id}
      aria-label={props.ariaLabel}
      type={props.type}
      data-tooltip-id={inputId}
      onClick={onSingleClick}
      onDoubleClick={onEnterEditing}
      onChange={e => {
        setContent(e.target.value);
        props.onValueChange?.(e.target.value);
      }}
      capture={false}
      disabled={props.disabled ?? false}
      value={content}
      invalid={props.invalid}
      autoComplete={props.autoComplete}
      autoFocus={props.autoFocus}
      className={classNames('sb-input', {
        'sb-input-disabled': !isEditing && props.isHidden,
        'sb-input-error': !!validationError,
        'sb-input-hidden': props.isHidden,
      })}
      keyfilter={props.keyfilter}
      placeholder={props.placeholder}
      readOnly={!isEditing && props.isHidden}
      onBlur={onBlur}
      tooltip={props.tooltip}
      onKeyDown={onKeyDown}
    />
  );

  return (
    <div className="flex flex-column gap-2 w-full">
      <If condition={props.id && props.label}>
        <label className="sb-input-label" htmlFor={props.id}>
          {props.label}
        </label>
      </If>
      {/* A new tooltip for every error. Otherwise, an error set while the last one is still fading out
          stays hidden, since the fade out ends after it. */}
      <If condition={!props.inlineError}>
        <Tooltip
          key={validationError}
          id={inputId}
          ref={tooltipRef}
          isOpen={!!validationError}
          content={validationError ?? undefined}
          place="right"
        />
      </If>
      <Choose>
        <When condition={props.doubleClick}></When>
      </Choose>
      <Choose>
        <When condition={props.prefix}>
          <div className="sb-input-prefixed">
            <span className="sb-input-prefix" title={props.prefix}>
              {props.prefix}
            </span>
            {inputField}
          </div>
        </When>
        <Otherwise>{inputField}</Otherwise>
      </Choose>
      <If condition={props.inlineError && validationError}>
        <small className="sb-input-error-text" role="alert">
          {validationError}
        </small>
      </If>
    </div>
  );
});

export default SBInput;
