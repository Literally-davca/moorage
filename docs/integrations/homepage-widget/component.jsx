// gethomepage: src/widgets/moorage/component.jsx
import Block from "components/services/widget/block";
import Container from "components/services/widget/container";

import useWidgetAPI from "utils/proxy/use-widget-api";

export default function Component({ service }) {
  const { widget } = service;
  const { data, error } = useWidgetAPI(widget, "summary");

  if (error) {
    return <Container service={service} error={error} />;
  }

  return (
    <Container service={service}>
      <Block label="moorage.running" value={data && `${data.stacksRunning}/${data.stacksTotal}`} />
      <Block label="moorage.hosts" value={data && `${data.hostsOnline}/${data.hostsTotal}`} />
      <Block label="moorage.down" value={data?.checksDown} />
      <Block label="moorage.updates" value={data?.updatesAvailable} />
    </Container>
  );
}
