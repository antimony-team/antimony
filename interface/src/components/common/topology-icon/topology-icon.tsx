import React, {useState} from 'react';

import classNames from 'classnames';

import {Tooltip} from 'primereact/tooltip';

import {TopologyIconMap, TopologyType} from '@sb/types/domain/topology';

interface TopologyIconProps {
  type: TopologyType;
  className?: string;
}

// The icon of a topology, its tooltip tells the type of the topology
const TopologyIcon = (props: TopologyIconProps) => {
  // Set once the icon is there, the tooltip then binds to it
  const [icon, setIcon] = useState<HTMLSpanElement | null>(null);

  return (
    <>
      <span
        ref={setIcon}
        className={classNames('material-symbols-outlined', props.className)}
        // Keeps the title of an element around the icon, e.g. of a tab, from showing over the tooltip
        title=""
        aria-hidden="true"
      >
        {TopologyIconMap[props.type]}
      </span>
      <Tooltip
        target={icon ?? undefined}
        content={`${props.type} topology`}
        position="bottom"
        showDelay={500}
      />
    </>
  );
};

export default TopologyIcon;
