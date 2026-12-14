import React from 'react';

import classNames from 'classnames';

import TopologyIcon from '@sb/components/common/topology-icon/topology-icon';
import {EditorDocument} from '@sb/lib/editor/document/editor-document';
import {TopologyDocument} from '@sb/lib/editor/document/topology-document';

interface DocumentIconProps {
  document: EditorDocument;
  className?: string;
}

const DocumentIcon = (props: DocumentIconProps) => {
  if (props.document instanceof TopologyDocument) {
    return (
      <TopologyIcon type={props.document.type} className={props.className} />
    );
  }

  return (
    <span
      className={classNames('material-symbols-outlined', props.className)}
      aria-hidden="true"
    >
      {props.document.icon}
    </span>
  );
};

export default DocumentIcon;
