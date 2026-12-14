import React from 'react';

import {TopologyType} from '@sb/types/domain/topology';

import './topology-type-choice.sass';

const types = [
  {
    value: TopologyType.Containerlab,
    label: 'containerlab',
    description:
      'The nodes and links as containerlab deploys them. Edit them in the graph or the code.',
  },
  {
    value: TopologyType.Netlab,
    label: 'netlab',
    description:
      'netlab generates the lab from a short topology and configures the nodes. Edit it in the code.',
  },
];

interface TopologyTypeChoiceProps {
  value: TopologyType;
  onChange: (type: TopologyType) => void;
}

/**
 * The choice of the type of a new topology, which can't be changed later.
 */
const TopologyTypeChoice = (props: TopologyTypeChoiceProps) => {
  return (
    <fieldset className="sb-topology-type-choice">
      <legend className="sb-input-label">Type</legend>
      <div className="sb-topology-type-choice-options">
        {types.map(type => (
          <label key={type.value} className="sb-topology-type-choice-option">
            <input
              type="radio"
              name="topology-type"
              value={type.value}
              checked={props.value === type.value}
              onChange={() => props.onChange(type.value)}
            />
            <span className="sb-topology-type-choice-text">
              <span className="sb-topology-type-choice-label">
                {type.label}
              </span>
              <span className="sb-topology-type-choice-description">
                {type.description}
              </span>
            </span>
          </label>
        ))}
      </div>
      <p className="sb-topology-type-choice-hint">
        <span className="material-symbols-outlined" aria-hidden="true">
          info
        </span>
        The type can't be changed later. netlab runs code from the topology on
        the server, so with the topology policy on, only admins can generate it
        and create labs from it.
      </p>
    </fieldset>
  );
};

export default TopologyTypeChoice;
