// gethomepage: src/widgets/moorage/widget.js
import credentialedProxyHandler from "utils/proxy/handlers/credentialed";
import { asJson } from "utils/proxy/api-helpers";

const widget = {
  api: "{url}/api/integrations/{endpoint}",
  proxyHandler: credentialedProxyHandler,

  mappings: {
    summary: {
      endpoint: "summary",
      // only the counters reach the browser, not the stack and check names
      map: (data) => asJson(data)?.summary,
    },
  },
};

export default widget;
