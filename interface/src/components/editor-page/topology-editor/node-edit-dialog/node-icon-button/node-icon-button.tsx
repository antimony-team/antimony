import React, {useRef} from 'react';

import {OverlayPanel} from 'primereact/overlaypanel';

import {useDeviceStore} from '@sb/lib/stores/root-store';
import {useReturnFocus} from '@sb/lib/utils/hooks';

interface NodeIconButtonProps {
  // The path of the icon the node is shown with
  iconPath: string;

  onSelect: (icon: string) => void;
}

/**
 * The icon of a node in its dialog, a click opens the icons to choose from.
 * Styled by the node dialog.
 */
const NodeIconButton = (props: NodeIconButtonProps) => {
  const overlayRef = useRef<OverlayPanel>(null);
  const anchorRef = useRef<HTMLButtonElement>(null);
  const returnFocus = useReturnFocus();

  const deviceStore = useDeviceStore();

  function onOpen(event: React.SyntheticEvent) {
    overlayRef.current?.toggle(event, anchorRef.current!);
  }

  function onSelect(icon: string) {
    props.onSelect(icon);
    overlayRef.current?.hide();
  }

  return (
    <>
      <button
        type="button"
        className="sb-node-edit-dialog-icon"
        ref={anchorRef}
        aria-label="Change icon"
        onClick={onOpen}
      >
        <img src={props.iconPath} alt="" />
        <span className="sb-node-edit-dialog-icon-badge" aria-hidden="true">
          <i className="pi pi-pencil" />
        </span>
      </button>
      <OverlayPanel
        ref={overlayRef}
        className="sb-node-edit-dialog-popover sb-icon-selector-panel"
        onShow={() => {
          returnFocus.onShow();
          overlayRef.current
            ?.getElement()
            ?.querySelector<HTMLElement>('[aria-pressed="true"], button')
            ?.focus();
        }}
        onHide={() => returnFocus.onHide(overlayRef.current?.getElement())}
      >
        <div className="sb-icon-selector-container">
          {deviceStore.getAllIcons().map(([icon, path]) => (
            <button
              key={icon}
              type="button"
              className="sb-icon-selector-entry"
              aria-pressed={props.iconPath.endsWith(`/${icon}.svg`)}
              onClick={() => onSelect(icon)}
            >
              <img src={path} alt="" />
              <span>{icon}</span>
            </button>
          ))}
        </div>
      </OverlayPanel>
    </>
  );
};

export default NodeIconButton;
