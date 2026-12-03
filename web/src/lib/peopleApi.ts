// Colleagues of a department or location (separate file, extends the API slice).
import { api } from "./api";

export interface PersonRow { id: string; name: string; jobTitle: string | null; department: string | null; departments?: string[]; location: string | null; photo: string | null; newbie?: boolean; code?: string }

const peopleApi = api.injectEndpoints({
  endpoints: (b) => ({
    peopleList: b.query<{ people: PersonRow[] }, { department?: string; location?: string }>({
      query: ({ department, location }) => `/people?${new URLSearchParams({ ...(department ? { department } : {}), ...(location ? { location } : {}) })}`,
    }),
  }),
});

export const { usePeopleListQuery } = peopleApi;

/** Link to the people list of a department / location. */
export const groupHref = (kind: "department" | "location", value: string) => `/people?${new URLSearchParams({ [kind]: value })}`;
