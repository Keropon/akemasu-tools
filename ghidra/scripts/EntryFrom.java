// EntryFrom.java - decompile the program entry function + its direct callees.
// Usage: analyzeHeadless ... -postScript EntryFrom.java <entry-hex> <outfile>
import ghidra.app.script.GhidraScript;
import ghidra.app.decompiler.DecompInterface;
import ghidra.app.decompiler.DecompileResults;
import ghidra.program.model.address.Address;
import ghidra.program.model.address.AddressSet;
import ghidra.program.model.listing.*;
import ghidra.program.model.symbol.*;
import java.io.PrintWriter;
import java.util.*;

public class EntryFrom extends GhidraScript {
    public void run() throws Exception {
        String[] args = getScriptArgs();
        long entry = Long.decode(args[0]);
        Address a = currentProgram.getAddressFactory().getDefaultAddressSpace().getAddress(entry);
        PrintWriter w = new PrintWriter(args[1], "UTF-8");

        // make sure the entry is disassembled and is a function
        disassemble(a);
        FunctionManager fm = currentProgram.getFunctionManager();
        Function f = fm.getFunctionAt(a);
        if (f == null) f = createFunction(a, null);
        if (f == null) { w.println("// FAILED to create function at " + a); w.close(); return; }

        DecompInterface decomp = new DecompInterface();
        decomp.openProgram(currentProgram);

        // collect callees from the entry function body first (call refs)
        TreeSet<Address> callees = new TreeSet<>();
        ReferenceManager rm = currentProgram.getReferenceManager();
        InstructionIterator ii = currentProgram.getListing().getInstructions(f.getBody(), true);
        while (ii.hasNext()) {
            Instruction ins = ii.next();
            Reference[] refs = rm.getReferencesFrom(ins.getAddress());
            for (Reference r : refs) {
                if (r.getReferenceType().isCall()) {
                    callees.add(r.getToAddress());
                }
            }
        }
        w.println("// entry=" + a + " function=" + f.getName() + " size=0x" + Long.toHexString(f.getBody().getNumAddresses()));
        w.println("// direct callees: " + callees.size());
        for (Address c : callees) {
            Function cf = fm.getFunctionAt(c);
            w.println("//   call -> " + (cf != null ? cf.getName() : "NONFUNC") + " @ " + c);
        }
        w.println();

        // decompile entry + each callee (create missing functions first)
        TreeSet<Address> todo = new TreeSet<>();
        todo.add(a);
        todo.addAll(callees);
        for (Address c : todo) {
            Function cf = fm.getFunctionAt(c);
            if (cf == null && c.equals(a) == false) {
                try { cf = createFunction(c, null); } catch (Exception e) { cf = null; }
            }
            if (cf == null) { w.println("/* no function at " + c + " */"); continue; }
            w.println("/* ===== " + cf.getName() + " @ " + cf.getEntryPoint() + " size=0x" + Long.toHexString(cf.getBody().getNumAddresses()) + " ===== */");
            DecompileResults res = decomp.decompileFunction(cf, 180, monitor);
            if (res.decompileCompleted()) w.println(res.getDecompiledFunction().getC());
            else w.println("/* decompile failed: " + res.getErrorMessage() + " */");
            w.println();
        }
        decomp.dispose();
        w.close();
        println("WROTE " + args[1] + " (" + todo.size() + " funcs)");
    }
}